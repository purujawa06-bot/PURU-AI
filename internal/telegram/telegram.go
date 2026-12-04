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

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	"github.com/mymmrac/telego/telegoutil"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
)

// API wraps a telego bot.
type API struct {
	bot *telego.Bot
	hc  *http.Client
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
	opts := []telego.BotOption{telego.WithHTTPClient(hc)}
	if serverURL != "" {
		opts = append(opts, telego.WithAPIServer(serverURL))
	}
	bot, err := telego.NewBot(token, opts...)
	if err != nil {
		return nil, err
	}
	return &API{bot: bot, hc: hc}, nil
}

// TelegramError is a non-OK response from the Bot API.
type TelegramError struct {
	Code       int
	Message    string
	Method     string
	RetryAfter int
}

func (e *TelegramError) Error() string {
	s := "telegram " + e.Method + ": " + strconv.Itoa(e.Code) + " " + e.Message
	if e.RetryAfter > 0 {
		s += " (retry_after=" + strconv.Itoa(e.RetryAfter) + "s)"
	}
	return s
}

// IsConflict matches the old conflict detection.
func (e *TelegramError) IsConflict() bool {
	return e.Code == 409 || strings.Contains(strings.ToLower(e.Message), "conflict")
}

// wrapErr converts a telego API error into TelegramError, preserving Code and retry_after.
// Non-API errors pass through.
func wrapErr(method string, err error) error {
	if err == nil {
		return nil
	}
	var terr *telegoapi.Error
	if errors.As(err, &terr) {
		te := &TelegramError{Code: terr.ErrorCode, Message: terr.Description, Method: method}
		if terr.Parameters != nil {
			te.RetryAfter = terr.Parameters.RetryAfter
		}
		return te
	}
	return err
}

// ---------------------------------------------------------------------------
// Data model (subset needed by the bot)
// ---------------------------------------------------------------------------

type Update struct {
	UpdateID int64
	Message  *Message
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

// ---------------------------------------------------------------------------
// Bot API methods used by the app
// ---------------------------------------------------------------------------

func (a *API) GetMe(ctx context.Context) (*User, error) {
	u, err := a.bot.GetMe(ctx)
	if err != nil {
		return nil, wrapErr("getMe", err)
	}
	return &User{ID: u.ID, Username: u.Username}, nil
}

func (a *API) DeleteWebhook(ctx context.Context, dropPending bool) error {
	return wrapErr("deleteWebhook", a.bot.DeleteWebhook(ctx, &telego.DeleteWebhookParams{
		DropPendingUpdates: dropPending,
	}))
}

// botCommands returns the Telegram command menu for the selected language.
func botCommands(lang string) []telego.BotCommand {
	if strings.ToLower(strings.TrimSpace(lang)) == "id" {
		return []telego.BotCommand{
			{Command: "start", Description: "Mulai percakapan"},
			{Command: "menu", Description: "Tampilkan menu"},
			{Command: "clear", Description: "Bersihkan riwayat dan goal"},
			{Command: "token", Description: "Lihat penggunaan token"},
			{Command: "stop", Description: "Hentikan tugas yang berjalan"},
			{Command: "status", Description: "Lihat status bot"},
			{Command: "model", Description: "Lihat atau ganti model AI"},
			{Command: "goal", Description: "Lihat, atur, jeda, atau hapus goal"},
			{Command: "sched", Description: "Daftar jadwal"},
			{Command: "skills", Description: "Daftar skill terpasang"},
		}
	}
	return []telego.BotCommand{
		{Command: "start", Description: "Start conversation"},
		{Command: "menu", Description: "Show menu"},
		{Command: "clear", Description: "Clear history and goal"},
		{Command: "token", Description: "Show token usage"},
		{Command: "stop", Description: "Stop the running task"},
		{Command: "status", Description: "Show bot status"},
		{Command: "model", Description: "List or switch AI model"},
		{Command: "goal", Description: "Show, set, pause, resume, or clear goal"},
		{Command: "sched", Description: "List scheduled jobs"},
		{Command: "skills", Description: "List installed skills"},
	}
}

// SetCommands registers the bot menu (non-fatal when it fails).
func (a *API) SetCommands(ctx context.Context, lang string) error {
	return wrapErr("setMyCommands", a.bot.SetMyCommands(ctx, &telego.SetMyCommandsParams{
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
		return nil, wrapErr("getChat", err)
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
		AllowedUpdates: []string{telego.MessageUpdates},
	})
	if err != nil {
		return nil, wrapErr("getUpdates", err)
	}
	out := make([]Update, 0, len(updates))
	for _, u := range updates {
		out = append(out, toUpdate(u))
	}
	return out, nil
}

// SendMessage sends text; opts supports "parse_mode" (string),
// "reply_to_message_id" (int/int64), and "link_preview_options" (map or *telego.LinkPreviewOptions).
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
	if lp, ok := opts["link_preview_options"].(*telego.LinkPreviewOptions); ok {
		p.LinkPreviewOptions = lp
	} else if m, ok := opts["link_preview_options"].(map[string]any); ok {
		p.LinkPreviewOptions = &telego.LinkPreviewOptions{IsDisabled: optBool(m["is_disabled"])}
	} else if dis, ok := opts["disable_web_page_preview"].(bool); ok && dis {
		p.LinkPreviewOptions = &telego.LinkPreviewOptions{IsDisabled: true}
	}
	m, err := a.bot.SendMessage(ctx, p)
	if err != nil {
		return 0, wrapErr("sendMessage", err)
	}
	return int64(m.MessageID), nil
}

func optBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func (a *API) DeleteMessage(ctx context.Context, chatID int64, messageID int64) error {
	return wrapErr("deleteMessage", a.bot.DeleteMessage(ctx, &telego.DeleteMessageParams{
		ChatID:    telego.ChatID{ID: chatID},
		MessageID: int(messageID),
	}))
}

// EditMessage replaces a sent message's text. parseMode is optional ("HTML", etc.).
func (a *API) EditMessage(ctx context.Context, chatID int64, messageID int64, text string, parseMode ...string) error {
	p := &telego.EditMessageTextParams{
		ChatID:    telego.ChatID{ID: chatID},
		MessageID: int(messageID),
		Text:      sanitizeText(text),
	}
	if len(parseMode) > 0 && parseMode[0] != "" {
		p.ParseMode = parseMode[0]
	}
	_, err := a.bot.EditMessageText(ctx, p)
	return wrapErr("editMessageText", err)
}

// SendChatAction sends a chat action like "typing".
func (a *API) SendChatAction(ctx context.Context, chatID int64, action string) error {
	if strings.TrimSpace(action) == "" {
		action = telego.ChatActionTyping
	}
	return wrapErr("sendChatAction", a.bot.SendChatAction(ctx, &telego.SendChatActionParams{
		ChatID: telego.ChatID{ID: chatID},
		Action: action,
	}))
}

// SendFile sends data as a document with a caption.
func (a *API) SendFile(ctx context.Context, chatID int64, filename string, data []byte, caption string) error {
	_, err := a.bot.SendDocument(ctx, &telego.SendDocumentParams{
		ChatID:   telego.ChatID{ID: chatID},
		Document: telegoutil.FileFromBytes(data, filename),
		Caption:  caption,
	})
	return wrapErr("sendDocument", err)
}

// DownloadFile fetches a user-uploaded file by file ID and writes it to
// destPath, creating parent dirs. Telegram limits bot downloads to 20MB.
func (a *API) DownloadFile(ctx context.Context, fileID, destPath string) error {
	f, err := a.bot.GetFile(ctx, &telego.GetFileParams{FileID: fileID})
	if err != nil {
		return wrapErr("getFile", err)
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
