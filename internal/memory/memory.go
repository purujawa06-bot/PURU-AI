// Package memory: model-generated conversation summaries.
//
// Flow (no history trimming anywhere else):
//   - Before each new prompt, the app counts history tokens.
//   - If history >= compaction trigger budget, Compact is called:
//     the model summarizes the full history into one markdown file under
//     <workspace>/memory/context/YYYY-MM-DD_HH-MM-SS.md, only the newest 20
//     files are kept, then history keeps only the last user+assistant exchange.
//   - The NEWEST summary is injected into the system prompt on every
//     request (see LatestSummary), so the AI keeps long-term context.
//     Older summaries stay in memory/context/ for reference only.
//   - On summarize failure Compact returns an error and history is kept
//     as-is (the next message retries).
//
// memory/MEMORY.md is NEVER touched here: it holds lasting user facts
// (name, hobby, personal info) written by the agent itself.
package memory

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/tokens"
)

// MaxSummaries keeps only this many newest files in memory/context/.
const MaxSummaries = 20

// summarizePrompt asks the model for a compact structured checkpoint. The
// summary is injected into the system prompt on the next request.
const summarizePrompt = `You MUST summarize the conversation transcript into a structured checkpoint for another agent to resume the work.

Use ONLY these Markdown sections in this exact order:
## Objective
## Requirements
## Decisions
## Work State
### Completed
### Active
### Blocked
## Next Move
## Relevant Files
## Important Context

Rules:
- If a message contains "PINNED USER GOAL (verbatim, do not narrow):", copy that goal into ## Objective VERBATIM (do not narrow it to the latest sub-step).
- If a message contains "PREVIOUS SUMMARY (merge, keep completed facts):", merge it. Newer history wins. Keep completed facts in Work State/Completed, keep still-relevant requirements/decisions, and drop resolved blockers or answered questions.
- If the previous summary uses older headings (# goal, # complete, # next-move, # relevant-file), rewrite it into this new format while preserving facts.
- Keep bullets short and factual. Preserve exact file paths, symbols, commands, error strings, URLs, and identifiers.
- Carry forward only user requests/questions that remain unanswered or need action; preserve exact wording when carried forward.
- In ## Relevant Files, list at most 15 paths, most important first, as "- ` + "`path`" + `: reason". If none, write "- (none)".
- In ## Next Move, give an ordered list. If none, write "1. (none)".
- In sections with no content, write "- (none)" (or "1. (none)" for Next Move).
- Write the summary in English, even when the conversation is in another language.
- Do not continue the task, do not call tools, and do not mention the compaction process.
- Return only the structured summary.

`

type Manager struct {
	Workspace string
	// Model summarizes history (retryModel: non-streaming call, 10x retry).
	// Nil = Compact fails closed (history is kept, next message retries).
	Model llms.Model
}

func New(workspace string) *Manager {
	return &Manager{Workspace: workspace}
}

// ContextDir is <workspace>/memory/context — where summary files live.
func (m *Manager) ContextDir() string {
	return filepath.Join(m.Workspace, "memory", "context")
}

// CompactWithSummary summarizes msgs with the model into
// memory/context/YYYY-MM-DD_HH-MM-SS.md (date+time only), prunes old files to
// MaxSummaries newest, and returns the workspace-relative path and summary text.
// memory/MEMORY.md is never touched. Returns ("","",nil) when there is nothing
// to summarize; returns an error (history kept) when no model is set or
// summarization fails.
func (m *Manager) CompactWithSummary(ctx context.Context, msgs []*messages.Message) (string, string, error) {
	return m.CompactWithSummaryBudget(ctx, msgs, 0)
}

// CompactWithSummaryBudget is CompactWithSummary with an input-token budget
// for the summarizer request. When the transcript is larger than the budget
// it is shortened progressively (clip large tool outputs, drop tool outputs,
// keep user text, omit oldest messages) instead of overflowing the model.
// A budget <= 0 keeps the legacy behavior (minimal clipping only).
func (m *Manager) CompactWithSummaryBudget(ctx context.Context, msgs []*messages.Message, maxInputTokens int) (string, string, error) {
	var live []*messages.Message
	for _, msg := range msgs {
		if msg != nil {
			live = append(live, msg)
		}
	}
	if len(live) == 0 {
		return "", "", nil
	}
	if m.Model == nil {
		return "", "", errNoModel
	}
	summary, err := m.summarize(ctx, live, maxInputTokens)
	if err != nil {
		return "", "", err
	}
	rel, err := m.saveSummary(summary, len(live))
	if err != nil {
		return "", "", err
	}
	m.prune()
	return rel, strings.TrimSpace(summary), nil
}

// Compact summarizes msgs and returns the saved summary path. For callers that
// also need the summary text, use CompactWithSummary.
func (m *Manager) Compact(ctx context.Context, msgs []*messages.Message) (string, error) {
	rel, _, err := m.CompactWithSummary(ctx, msgs)
	return rel, err
}

const summaryNudge = "Your previous response did not use the required summary format. Return ONLY the structured summary with these exact headings: ## Objective, ## Requirements, ## Decisions, ## Work State (### Completed, ### Active, ### Blocked), ## Next Move, ## Relevant Files, ## Important Context. Do not include preamble or commentary."

func summaryHasRequiredHeadings(s string) bool {
	s = strings.ToLower(s)
	// New format
	newReq := []string{"## objective", "## requirements", "## decisions", "## work state", "## next move", "## relevant files", "## important context"}
	newOK := true
	for _, h := range newReq {
		if !strings.Contains(s, h) {
			newOK = false
			break
		}
	}
	if newOK {
		for _, h := range []string{"### completed", "### active", "### blocked"} {
			if !strings.Contains(s, h) {
				return false
			}
		}
		return true
	}
	// Legacy format (accepted for backward compatibility)
	oldReq := []string{"# goal", "# complete", "# next-move", "# relevant-file"}
	for _, h := range oldReq {
		if !strings.Contains(s, h) {
			return false
		}
	}
	return true
}

func summaryText(resp *llms.ContentResponse) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	out := strings.TrimSpace(resp.Choices[0].Content)
	if out == "" {
		out = strings.TrimSpace(resp.Choices[0].ReasoningContent)
	}
	if out == "" {
		if v, ok := resp.Choices[0].GenerationInfo["ThinkingContent"].(string); ok {
			out = strings.TrimSpace(v)
		}
	}
	if out == "" {
		if v, ok := resp.Choices[0].GenerationInfo["ReasoningContent"].(string); ok {
			out = strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(out)
}

// Summary transcript levels, mirroring opencode's flattenAndDropOldest:
// 0 keeps everything (tool results clipped), then tool outputs get clipped,
// dropped, the transcript keeps user text only, and finally the oldest
// messages are omitted. The goal and previous summary stay pinned throughout.
const (
	transcriptFull = iota
	transcriptClip
	transcriptDropTools
	transcriptUserOnly
	transcriptOmitOldest
	transcriptLevels = transcriptOmitOldest + 1
)

// summarize calls the model (non-streaming) over the transcript. If the model
// ignores the required format, it gets one nudge before failing closed.
// maxInputTokens > 0 shrinks the transcript before and after a context
// overflow error, so the summarizer request itself never has to be the
// largest one in the session.
func (m *Manager) summarize(ctx context.Context, msgs []*messages.Message, maxInputTokens int) (string, error) {
	level := 0
	transcript := summarizePrompt + historyTextLevel(msgs, level, maxInputTokens)
	if maxInputTokens > 0 {
		for level < transcriptOmitOldest && tokens.Count(transcript) > maxInputTokens {
			level++
			transcript = summarizePrompt + historyTextLevel(msgs, level, maxInputTokens)
		}
	}
	log.Printf("[memory] summarize level=%d tokens=%d budget=%d msgs=%d", level, tokens.Count(transcript), maxInputTokens, len(msgs))

	out, err := m.generateSummary(ctx, transcript)
	for err != nil && level < transcriptOmitOldest && looksLikeContextOverflow(err) {
		level++
		transcript = summarizePrompt + historyTextLevel(msgs, level, maxInputTokens)
		log.Printf("[memory] summarize retry level=%d tokens=%d after overflow: %v", level, tokens.Count(transcript), err)
		out, err = m.generateSummary(ctx, transcript)
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "", errEmptySummary
	}
	if summaryHasRequiredHeadings(out) {
		return out + "\n", nil
	}

	// One nudge, then fail closed (caller keeps history as-is).
	nudgeReq := []llms.MessageContent{
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: transcript}}},
		{Role: llms.ChatMessageTypeAI, Parts: []llms.ContentPart{llms.TextContent{Text: out}}},
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: summaryNudge}}},
	}
	resp2, err := m.Model.GenerateContent(ctx, nudgeReq)
	if err != nil {
		return "", err
	}
	out2 := summaryText(resp2)
	if out2 == "" {
		return "", errEmptySummary
	}
	if !summaryHasRequiredHeadings(out2) {
		log.Printf("[memory] summary format invalid after nudge")
		return "", errInvalidSummary
	}
	return out2 + "\n", nil
}

// generateSummary asks the model for a summary; it returns only the text so
// summarize can retry with a shorter transcript on context overflow.
func (m *Manager) generateSummary(ctx context.Context, transcript string) (string, error) {
	req := []llms.MessageContent{{
		Role:  llms.ChatMessageTypeHuman,
		Parts: []llms.ContentPart{llms.TextContent{Text: transcript}},
	}}
	resp, err := m.Model.GenerateContent(ctx, req)
	if err != nil {
		return "", err
	}
	return summaryText(resp), nil
}

// looksLikeContextOverflow mirrors ai.IsContextOverflowError without importing
// the ai package (ai imports memory, so that would be an import cycle).
func looksLikeContextOverflow(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, p := range []string{
		"context length", "context window", "too many tokens", "maximum context",
		"token limit", "prompt is too long", "input is too long",
		"request too large", "content too large", "exceeds the model",
		"reduce the length", "max_tokens", "context_length_exceeded",
		"request entity too large", "status code: 413",
	} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// historyText flattens messages to "role: text" lines, including tool-call
// names+args and tool-result outputs (reasoning excluded). It is the level-0
// transcript: tool results are clipped so a single huge output cannot bloat
// the summary request.
func historyText(msgs []*messages.Message) string {
	return historyTextLevel(msgs, transcriptFull, 0)
}

// historyTextLevel flattens messages at the requested shortening level.
// budget > 0 lets the final level drop the oldest messages (after the pinned
// goal/previous summary) until the flattened text fits.
func historyTextLevel(msgs []*messages.Message, level, budget int) string {
	clip := func(s string, n int) string {
		if n <= 0 || len(s) <= n {
			return s
		}
		if n < 2 {
			n = 2
		}
		return s[:n/2] + " ... [truncated for summary] ... " + s[len(s)-n/2:]
	}

	// Decide which messages survive the final (omit-oldest) level.
	var selected []int
	for i, m := range msgs {
		if m != nil {
			selected = append(selected, i)
		}
	}
	if level >= transcriptOmitOldest && budget > 0 {
		// Keep the pinned prefix (goal + previous summary) and the newest
		// messages that fit; drop from the middle/oldest first.
		pinned := 0
		for pinned < len(selected) && pinned < 2 {
			txt := strings.TrimSpace(msgs[selected[pinned]].Text())
			if strings.HasPrefix(txt, PinnedGoalPrefix) || strings.HasPrefix(txt, PreviousSummaryPrefix) {
				pinned++
				continue
			}
			break
		}
		keep := append([]int{}, selected[:pinned]...)
		rest := selected[pinned:]
		var keptTail []int
		total := tokens.Count(summarizePrompt)
		for j := len(rest) - 1; j >= 0; j-- {
			n := tokens.Count(textForSummary(msgs[rest[j]], level, clip))
			if total+n > budget {
				break
			}
			total += n
			keptTail = append(keptTail, rest[j])
		}
		for j := len(keptTail) - 1; j >= 0; j-- {
			keep = append(keep, keptTail[j])
		}
		selected = keep
	}

	var sb strings.Builder
	for _, i := range selected {
		m := msgs[i]
		if m == nil {
			continue
		}
		text := textForSummary(m, level, clip)
		if strings.TrimSpace(text) == "" {
			continue
		}
		sb.WriteString(m.Role + ": " + text + "\n\n")
	}
	return sb.String()
}

// textForSummary renders one message at a shortening level. level >=
// transcriptUserOnly keeps only user-authored text (tool details dropped).
func textForSummary(m *messages.Message, level int, clip func(string, int) string) string {
	if m == nil {
		return ""
	}
	if level >= transcriptUserOnly {
		if m.Role != "user" {
			return ""
		}
		return clip(strings.TrimSpace(m.Text()), 1000)
	}
	text := m.Text()
	if messages.IsParts(m) {
		for _, p := range messages.ContentParts(m) {
			switch p.Type() {
			case "tool-call":
				if t := p.ToolCallText(); t != "" {
					text += "\n[tool-call] " + clip(t, 2000)
				}
			case "tool-result":
				if level >= transcriptDropTools {
					text += "\n[tool-result] [omitted for summary]"
					continue
				}
				if t := p.ResultText(); t != "" {
					limit := 1000
					if level >= transcriptClip {
						limit = 500
					}
					text += "\n[tool-result] " + clip(t, limit)
				}
			}
		}
	}
	if level >= transcriptClip {
		text = clip(text, 2000)
	}
	return strings.TrimSpace(text)
}

// Latest returns the content of the newest summary in memory/context/ ("" when
// none). Injected into the system prompt on every request.
func (m *Manager) Latest() string { return LatestSummary(m.Workspace) }

// LatestSummary reads the newest *.md summary in <workspace>/memory/context.
// Newest means highest filename (YYYY-MM-DD_HH-MM-SS sort lexicographically),
// not ModTime, so copies and clock skew cannot reorder history. The machine
// header prepended by saveSummary is stripped to save prompt tokens.
func LatestSummary(workspace string) string {
	dir := filepath.Join(workspace, "memory", "context")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".md") {
			continue
		}
		if n > best {
			best = n
		}
	}
	if best == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, best))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stripSummaryHeader(string(b)))
}

// stripSummaryHeader drops the machine-generated "<!-- Created: ... -->" first
// line prepended by saveSummary so it never wastes prompt tokens.
func stripSummaryHeader(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "<!-- Created:") {
		return s
	}
	if i := strings.Index(s, "-->"); i >= 0 {
		return strings.TrimSpace(s[i+3:])
	}
	return s
}

// saveSummary writes the file (deduping name collisions on same-second
// compactions) and returns the workspace-relative path with forward slashes.
// It prepends a machine-generated HTML comment with creation time and
// message count, so the model reading the summary knows its scope.
func (m *Manager) saveSummary(summary string, msgCount int) (string, error) {
	dir := m.ContextDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	now := time.Now()
	stamp := now.Format("2006-01-02_15-04-05")
	name := stamp + ".md"
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
			break
		}
		name = stamp + "-" + strconv.Itoa(i) + ".md"
	}
	header := "<!-- Created: " + now.Format("2006-01-02 15:04:05") +
		", covers ~" + strconv.Itoa(msgCount) + " msgs -->\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(header+summary), 0o644); err != nil {
		return "", err
	}
	return "memory/context/" + name, nil
}

// prune deletes oldest files beyond MaxSummaries newest (best-effort).
// Old .json dumps (from before the summarize era) count toward the cap
// too so they age out naturally. Newest means highest filename, not ModTime.
func (m *Manager) prune() {
	entries, err := os.ReadDir(m.ContextDir())
	if err != nil {
		return
	}
	var files []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || (!strings.HasSuffix(n, ".md") && !strings.HasSuffix(n, ".json")) {
			continue
		}
		files = append(files, n)
	}
	if len(files) <= MaxSummaries {
		return
	}
	sort.Strings(files)
	for _, name := range files[:len(files)-MaxSummaries] {
		if err := os.Remove(filepath.Join(m.ContextDir(), name)); err != nil {
			log.Printf("[memory] prune %s: %v", name, err)
		}
	}
}
