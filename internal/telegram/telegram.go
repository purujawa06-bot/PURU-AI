// Package telegram is a thin adapter over telego (long-polling Bot API).
// It keeps the bot's small local model (Update/Message/User/Chat) and its
// TelegramError semantics (409 conflict detection, 400 parse-entities check)
// so the app layer stays unchanged.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	"github.com/mymmrac/telego/telegoutil"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
)

// API wraps a telego bot.
type API struct {
	bot   *telego.Bot
	hc    *http.Client
	token string
}

// New builds the bot with the shared HTTP client.
func New(token string, hc *http.Client) (*API, error) {
	return newWithServer(token, hc, "")
}

// newWithServer is New with an overridable API server URL (tests point it at
// an httptest server; production always uses api.telegram.org).
func newWithServer(token string, hc *http.Client, serverURL string) (*API, error) {
	if hc == nil {
		hc = &http.Client{} // No timeout, let the API decide
	}
	opts := []telego.BotOption{
		telego.WithHTTPClient(hc),
		telego.WithLogger(newTelegoLogger(token)),
	}
	if serverURL != "" {
		opts = append(opts, telego.WithAPIServer(serverURL))
	}
	bot, err := telego.NewBot(token, opts...)
	if err != nil {
		return nil, err
	}
	return &API{bot: bot, hc: hc, token: token}, nil
}

// TelegramError is a non-OK response from the Bot API.
type TelegramError struct {
	Code    int
	Message string
	Method  string
}

func (e *TelegramError) Error() string {
	return "telegram " + e.Method + ": " + strconv.Itoa(e.Code) + " " + e.Message
}

// IsConflict matches the old conflict detection in index.ts.
func (e *TelegramError) IsConflict() bool {
	return e.Code == 409 || strings.Contains(strings.ToLower(e.Message), "conflict")
}

// wrapErr converts a telego API error into TelegramError, preserving Code for
// conflict (409) and parse-entities (400) checks. Non-API errors keep their
// original error chain but have the bot token redacted, because net/http
// errors include the full request URL (https://api.telegram.org/bot<token>/...).
func (a *API) wrapErr(method string, err error) error {
	if err == nil {
		return nil
	}
	var terr *telegoapi.Error
	if errors.As(err, &terr) {
		return &TelegramError{Code: terr.ErrorCode, Message: terr.Description, Method: method}
	}
	if a != nil && a.token != "" && strings.Contains(err.Error(), a.token) {
		return &redactedError{
			msg: strings.ReplaceAll(err.Error(), a.token, "BOT_TOKEN"),
			err: err,
		}
	}
	return err
}

// redactedError preserves Unwrap so errors.Is/As checks (context cancellation,
// etc.) keep working after the token is stripped from the message.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// ---------------------------------------------------------------------------
// Data model (subset needed by the bot)
// ---------------------------------------------------------------------------

type Update struct {
	UpdateID      int64
	Message       *Message
	CallbackQuery *CallbackQuery
}

type CallbackQuery struct {
	ID        string
	From      *User
	Chat      *Chat
	MessageID int64
	Data      string
}

type User struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string
}

type Chat struct {
	ID   int64
	Type string
}

type Message struct {
	MessageID int64
	From      *User
	Chat      *Chat
	Text      string
	// Attachment is set when the user sends a file/photo; Text carries the
	// message text or the media caption.
	Attachment *Attachment
}

// Attachment is a user-sent file (document or photo) to be downloaded.
type Attachment struct {
	FileID   string
	Filename string
	MimeType string
	Size     int64
}

func toUpdate(u telego.Update) Update {
	out := Update{UpdateID: int64(u.UpdateID)}
	if u.Message != nil {
		out.Message = toMessage(u.Message)
	}
	if u.CallbackQuery != nil {
		out.CallbackQuery = toCallbackQuery(u.CallbackQuery)
	}
	return out
}

func toCallbackQuery(q *telego.CallbackQuery) *CallbackQuery {
	if q == nil {
		return nil
	}
	out := &CallbackQuery{
		ID:   q.ID,
		Data: q.Data,
		From: &User{ID: q.From.ID, Username: q.From.Username, FirstName: q.From.FirstName, LastName: q.From.LastName},
	}
	if q.Message != nil {
		if m, ok := q.Message.(*telego.Message); ok && m != nil {
			out.MessageID = int64(m.MessageID)
			out.Chat = &Chat{ID: m.Chat.ID, Type: m.Chat.Type}
		}
	}
	return out
}

func toMessage(m *telego.Message) *Message {
	if m == nil {
		return nil
	}
	out := &Message{
		MessageID: int64(m.MessageID),
		Text:      m.Text,
		Chat:      &Chat{ID: m.Chat.ID, Type: m.Chat.Type},
	}
	if out.Text == "" {
		out.Text = m.Caption
	}
	if m.From != nil {
		out.From = &User{ID: m.From.ID, Username: m.From.Username, FirstName: m.From.FirstName, LastName: m.From.LastName}
	}
	switch {
	case m.Document != nil && m.Document.FileID != "":
		name := m.Document.FileName
		if name == "" {
			name = "file_" + m.Document.FileUniqueID + extForMime(m.Document.MimeType)
		}
		out.Attachment = &Attachment{FileID: m.Document.FileID, Filename: name, MimeType: m.Document.MimeType, Size: m.Document.FileSize}
	case len(m.Photo) > 0:
		largest := m.Photo[0]
		for _, p := range m.Photo[1:] {
			if p.Width*p.Height > largest.Width*largest.Height {
				largest = p
			}
		}
		out.Attachment = &Attachment{FileID: largest.FileID, Filename: "photo_" + largest.FileUniqueID + ".jpg", MimeType: "image/jpeg", Size: int64(largest.FileSize)}
	}
	return out
}

// extForMime maps a MIME type to a preferred extension, defaulting to .bin.
func extForMime(mimeType string) string {
	if mimeType == "" {
		return ".bin"
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

// Button is a neutral inline keyboard button.
type Button struct {
	Text string
	Data string
}

// InlineKeyboard is a neutral inline keyboard markup.
type InlineKeyboard struct {
	Rows [][]Button
}

func toTelegoMarkup(kb *InlineKeyboard) *telego.InlineKeyboardMarkup {
	if kb == nil || len(kb.Rows) == 0 {
		return nil
	}
	rows := make([][]telego.InlineKeyboardButton, 0, len(kb.Rows))
	for _, row := range kb.Rows {
		if len(row) == 0 {
			continue
		}
		btns := make([]telego.InlineKeyboardButton, 0, len(row))
		for _, b := range row {
			btns = append(btns, telego.InlineKeyboardButton{Text: b.Text, CallbackData: b.Data})
		}
		rows = append(rows, btns)
	}
	if len(rows) == 0 {
		return nil
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// ---------------------------------------------------------------------------
// Bot API methods used by the app
// ---------------------------------------------------------------------------

func (a *API) GetMe(ctx context.Context) (*User, error) {
	u, err := a.bot.GetMe(ctx)
	if err != nil {
		return nil, a.wrapErr("getMe", err)
	}
	return &User{ID: u.ID, Username: u.Username}, nil
}

// GetMeRetry calls GetMe with retries for transient network failures (e.g.
// connection reset right after a PaaS cold start). Bot API errors (invalid
// token, etc.) are not retried because the API responded.
func (a *API) GetMeRetry(ctx context.Context, attempts int) (*User, error) {
	return a.getMeRetry(ctx, attempts, time.Second)
}

func (a *API) getMeRetry(ctx context.Context, attempts int, delay time.Duration) (*User, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
			delay *= 2
		}
		u, err := a.GetMe(ctx)
		if err == nil {
			return u, nil
		}
		lastErr = err
		var tgErr *TelegramError
		if errors.As(err, &tgErr) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

func (a *API) DeleteWebhook(ctx context.Context, dropPending bool) error {
	return a.wrapErr("deleteWebhook", a.bot.DeleteWebhook(ctx, &telego.DeleteWebhookParams{
		DropPendingUpdates: dropPending,
	}))
}

// botCommands returns the Telegram command menu for the selected language.
func botCommands(lang string) []telego.BotCommand {
	if strings.ToLower(strings.TrimSpace(lang)) == "id" {
		return []telego.BotCommand{
			{Command: "menu", Description: "Tampilkan menu"},
			{Command: "init", Description: "Atur profil Anda"},
			{Command: "settings", Description: "Atur bot (model, akses, bahasa)"},
			{Command: "clear", Description: "Bersihkan riwayat dan goal"},
			{Command: "token", Description: "Lihat penggunaan token"},
			{Command: "compact", Description: "Ringkas riwayat percakapan sekarang"},
			{Command: "stop", Description: "Hentikan tugas yang berjalan"},
			{Command: "model", Description: "Lihat atau ganti model AI"},
			{Command: "goal", Description: "Lihat, atur, jeda, atau hapus goal"},
			{Command: "sched", Description: "Daftar jadwal"},
			{Command: "mcp", Description: "Kelola server MCP"},
			{Command: "skills", Description: "Daftar skill terpasang"},
			{Command: "update", Description: "Cek/update versi PURU"},
		}
	}
	return []telego.BotCommand{
		{Command: "menu", Description: "Show menu"},
		{Command: "init", Description: "Set up your profile"},
		{Command: "settings", Description: "Configure bot (model, access, language)"},
		{Command: "clear", Description: "Clear history and goal"},
		{Command: "token", Description: "Show token usage"},
		{Command: "compact", Description: "Summarize conversation history now"},
		{Command: "stop", Description: "Stop the running task"},
		{Command: "model", Description: "List or switch AI model"},
		{Command: "goal", Description: "Show, set, pause, resume, or clear goal"},
		{Command: "sched", Description: "List scheduled jobs"},
		{Command: "mcp", Description: "Manage MCP servers"},
		{Command: "skills", Description: "List installed skills"},
		{Command: "update", Description: "Check/update PURU version"},
	}
}

// SetCommands registers the bot menu (non-fatal when it fails).
func (a *API) SetCommands(ctx context.Context, lang string) error {
	return a.wrapErr("setMyCommands", a.bot.SetMyCommands(ctx, &telego.SetMyCommandsParams{
		Commands: botCommands(lang),
	}))
}

// GetTelegramUser fetches a user's name, id and info live via getChat.
// Works for any user id the bot may look up (fails for unknown users).
func (a *API) GetTelegramUser(ctx context.Context, userID int64) (*ai.TelegramUserInfo, error) {
	c, err := a.bot.GetChat(ctx, &telego.GetChatParams{
		ChatID: telego.ChatID{ID: userID},
	})
	if err != nil {
		return nil, a.wrapErr("getChat", err)
	}
	return &ai.TelegramUserInfo{
		ID: c.ID, Username: c.Username,
		FirstName: c.FirstName, LastName: c.LastName, Bio: c.Bio,
	}, nil
}

// GetUpdates long-polls (timeout seconds). Multiple updates can be returned;
// the caller processes them sequentially.
func (a *API) GetUpdates(ctx context.Context, offset int64, timeout int) ([]Update, error) {
	updates, err := a.bot.GetUpdates(ctx, &telego.GetUpdatesParams{
		Offset:         int(offset),
		Timeout:        timeout,
		AllowedUpdates: []string{telego.MessageUpdates, telego.CallbackQueryUpdates},
	})
	if err != nil {
		return nil, a.wrapErr("getUpdates", err)
	}
	out := make([]Update, 0, len(updates))
	for _, u := range updates {
		out = append(out, toUpdate(u))
	}
	return out, nil
}

// SendMessage sends text; opts supports "parse_mode" (string),
// "reply_to_message_id" (int/int64), and "reply_markup" (*InlineKeyboard).
// Returns the sent message id.
func (a *API) SendMessage(ctx context.Context, chatID int64, text string, opts map[string]any) (int64, error) {
	p := &telego.SendMessageParams{
		ChatID: telego.ChatID{ID: chatID},
		Text:   sanitizeText(text),
	}
	if pm, _ := opts["parse_mode"].(string); pm != "" {
		p.ParseMode = pm
	}
	if id := optInt(opts["reply_to_message_id"]); id > 0 {
		p.ReplyParameters = &telego.ReplyParameters{MessageID: int(id)}
	}
	if kb, ok := opts["reply_markup"].(*InlineKeyboard); ok {
		if m := toTelegoMarkup(kb); m != nil {
			p.ReplyMarkup = m
		}
	}
	m, err := a.bot.SendMessage(ctx, p)
	if err != nil {
		return 0, a.wrapErr("sendMessage", err)
	}
	return int64(m.MessageID), nil
}

// SendMessageWithMarkup sends an HTML message with inline keyboard markup.
func (a *API) SendMessageWithMarkup(ctx context.Context, chatID int64, text string, kb *InlineKeyboard) (int64, error) {
	return a.SendMessage(ctx, chatID, text, map[string]any{
		"parse_mode":   "HTML",
		"reply_markup": kb,
	})
}

func (a *API) DeleteMessage(ctx context.Context, chatID int64, messageID int64) error {
	return a.wrapErr("deleteMessage", a.bot.DeleteMessage(ctx, &telego.DeleteMessageParams{
		ChatID:    telego.ChatID{ID: chatID},
		MessageID: int(messageID),
	}))
}

// EditMessage replaces a sent message's text (live tool-call preview).
func (a *API) EditMessage(ctx context.Context, chatID int64, messageID int64, text string) error {
	_, err := a.bot.EditMessageText(ctx, &telego.EditMessageTextParams{
		ChatID:    telego.ChatID{ID: chatID},
		MessageID: int(messageID),
		Text:      sanitizeText(text),
	})
	return a.wrapErr("editMessageText", err)
}

// EditMessageWithMarkup edits message text and inline keyboard (HTML parse mode).
func (a *API) EditMessageWithMarkup(ctx context.Context, chatID int64, messageID int64, text string, kb *InlineKeyboard) error {
	p := &telego.EditMessageTextParams{
		ChatID:    telego.ChatID{ID: chatID},
		MessageID: int(messageID),
		Text:      sanitizeText(text),
		ParseMode: "HTML",
	}
	if m := toTelegoMarkup(kb); m != nil {
		p.ReplyMarkup = m
	}
	_, err := a.bot.EditMessageText(ctx, p)
	return a.wrapErr("editMessageText", err)
}

// AnswerCallback acknowledges a callback query (toast/alert).
func (a *API) AnswerCallback(ctx context.Context, callbackID string, text string, alert bool) error {
	return a.wrapErr("answerCallbackQuery", a.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: callbackID,
		Text:            text,
		ShowAlert:       alert,
	}))
}

// SendFile sends data as a document with a caption.
func (a *API) SendFile(ctx context.Context, chatID int64, filename string, data []byte, caption string) error {
	_, err := a.bot.SendDocument(ctx, &telego.SendDocumentParams{
		ChatID:   telego.ChatID{ID: chatID},
		Document: telegoutil.FileFromBytes(data, filename),
		Caption:  caption,
	})
	return a.wrapErr("sendDocument", err)
}

// DownloadFile fetches a user-uploaded file by file ID and writes it to
// destPath, creating parent dirs. Telegram limits bot downloads to 20MB.
func (a *API) DownloadFile(ctx context.Context, fileID, destPath string) error {
	f, err := a.bot.GetFile(ctx, &telego.GetFileParams{FileID: fileID})
	if err != nil {
		return a.wrapErr("getFile", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.bot.FileDownloadURL(f.FilePath), nil)
	if err != nil {
		return err
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}

func optInt(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return 0
}

// sanitizeText replaces invalid UTF-8 byte sequences (which can leak in from
// model output or scraped content) with U+FFFD so Telegram never rejects the
// request with "400 text must be encoded in UTF-8".
func sanitizeText(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}
