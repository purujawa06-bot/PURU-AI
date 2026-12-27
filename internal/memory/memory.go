// Package memory: model-generated conversation summaries.
//
// Flow (no history trimming anywhere else):
//   - Before each new prompt, the app counts history tokens.
//   - If history >= compaction trigger budget, Compact is called:
//     the model summarizes the full history into one markdown file under
//     <workspace>/memory/context/YYYY-MM-DD_HH-MM-SS.md (per-user summaries
//     live in memory/context/<userID>/), only the newest 20 files per user
//     are kept, then history keeps only the last user+assistant exchange.
//   - The NEWEST summary for that user is injected into the system prompt
//     on every request (see LatestSummaryForUser), so the AI keeps
//     long-term context. Older summaries stay for reference only.
//   - On summarize failure Compact returns an error and history is kept
//     as-is (the next message retries).
//
// Conversation compaction NEVER touches memory/MEMORY.md (it holds lasting
// user facts written by the agent itself). The one exception is the separate
// background workspace-file compaction (filecompact.go): when an injected
// .md file (AGENTS.md, SOUL.md, USER.md, memory/MEMORY.md) grows past its
// token trigger, an AI rewrite condenses it in the background, keeping the
// original as <file>.bak.
package memory

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/tokens"
)

// MaxSummaries keeps only this many newest files in memory/context/.
const MaxSummaries = 20

// summaryTemplateText is the canonical checkpoint template. Sections may
// be omitted when they do not apply; normalizeSummary fills any missing
// recognized section with a placeholder when rebuilding the summary.
const summaryTemplateText = `## Objective
## Requirements
## Decisions
## Work State
### Completed
### Active
### Blocked
## Next Move
## Relevant Files
## Important Context`

// summaryInstruction is the final human message of the structured summary
// request (adapted from OpenCode buildPrompt). update=true merges a
// previous summary into a new checkpoint; update=false creates a fresh one.
func summaryInstruction(update bool) string {
	intro := "Summarize the conversation above into a structured checkpoint that another agent can use to resume the work. Create the summary from the conversation only."
	if update {
		intro = "Update the previous summary using the conversation above. The transcript contains the previous summary for merging: merge it with the newer history instead of starting from scratch. Newer history wins where they conflict."
	}
	return intro + `

Use this template. Omit a section only when it does not apply to this conversation; do not invent content to fill a section:
` + summaryTemplateText + `

Rules:
- Keep bullets concise and factual. Preserve exact file paths, symbols, commands, error strings, URLs, and identifiers.
- Carry forward only user requests/questions that remain unanswered or need action; when carried forward, preserve their exact wording.
- Preserve workflow state exactly as stated (for example committed, pushed, uncommitted, merged, passing/failing) and any branch or repository state mentioned.
- In ## Relevant Files, list at most 15 paths, most important first, as "- ` + "`path`" + `: reason".
- In ## Next Move, give an ordered list of the next steps.
- Summarize only what the user and assistant said and did. Leave out system, setup, and instruction-file content (system prompts, AGENTS/instruction files, tool definitions, and other injected instructions) unless the user or assistant actually discussed them.
- Read the previous summary first, then the whole conversation in order — user messages, assistant replies, tool calls, and tool results, including tool results that were already truncated (their "...[truncated]..." markers are part of the evidence). Decide ## Objective only after reading all of it.
- If a message contains "PINNED USER GOAL (verbatim, do not narrow):", that is an explicit user goal set with /goal: copy it into ## Objective VERBATIM (do not narrow it to the latest sub-step, and do not replace it with a newer prompt).
- If there is no pinned /goal goal, derive ## Objective from the conversation: start from the previous summary's ## Objective when one exists. If the latest user messages continue, clarify, or refine that work, keep that objective — resolving vague follow-ups ("lanjut", "kirim ke sini", "yang itu", "continue") against the conversation and tool results so ## Objective names the concrete deliverable, never a placeholder like "continue the task". If the user clearly supersedes the old task or switches to a different one, ## Objective becomes the new task; record the superseded objective and the user's change in ## Decisions, keep its finished facts in Work State/Completed, and drop its still-open items from Active/Next Move. Never leave two competing objectives in ## Objective.
- Use tool calls and tool results as the evidence for Work State: mark a step Completed only when a tool result (or the assistant's final answer) shows it actually finished. A truncated tool result is partial evidence — preserve the visible facts exactly (file paths, commands, errors, ok/status values), note that the output was truncated, and never invent the unseen remainder or claim success beyond what is visible.
- If a message contains "PREVIOUS SUMMARY (merge, keep completed facts):", merge it. Newer history wins. Keep completed facts in Work State/Completed, keep still-relevant requirements/decisions, and drop resolved blockers or answered questions.
- If the previous summary uses older headings (# goal, # complete, # next-move, # relevant-file), rewrite it into this format while preserving facts.
- Do not continue the task, do not call tools, do not mention compaction or summarization, and do not mention this instruction.
- Return only the structured summary.
`
}

type Manager struct {
	Workspace string
	// Model summarizes history (retryModel: non-streaming call, 10x retry).
	// Nil = Compact fails closed (history is kept, next message retries).
	Model llms.Model

	// Workspace-file compaction state (filecompact.go), guarded by
	// fileCompactMu and lazily initialized: paths with a rewrite in flight,
	// the token size at the last attempt per path (retry suppression), and
	// a stat-signature cache so unchanged files are not re-tokenized on
	// every check.
	fileCompactMu     sync.Mutex
	fileCompactActive map[string]bool
	fileCompactTried  map[string]int
	fileCompactSigs   map[string]fileTokenSig
}

func New(workspace string) *Manager {
	return &Manager{Workspace: workspace}
}

// ContextDir is <workspace>/memory/context — where summary files live.
func (m *Manager) ContextDir() string { return m.ContextDirForUser(0) }

// ContextDirForUser is where a user's summary files live: userID 0 uses
// <workspace>/memory/context (legacy single-user/CLI), other users use
// <workspace>/memory/context/<userID>.
func (m *Manager) ContextDirForUser(userID int64) string {
	if userID == 0 {
		return filepath.Join(m.Workspace, "memory", "context")
	}
	return filepath.Join(m.Workspace, "memory", "context", strconv.FormatInt(userID, 10))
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
	return m.CompactWithSummaryBudgetForUserModel(ctx, msgs, maxInputTokens, 0, nil)
}

// CompactWithSummaryBudgetForUser is CompactWithSummaryBudget saving into
// the per-user context dir (userID 0 = legacy shared dir).
func (m *Manager) CompactWithSummaryBudgetForUser(ctx context.Context, msgs []*messages.Message, maxInputTokens int, userID int64) (string, string, error) {
	return m.CompactWithSummaryBudgetForUserModel(ctx, msgs, maxInputTokens, userID, nil)
}

// CompactWithSummaryBudgetForUserModel is CompactWithSummaryBudgetForUser
// with a per-call summarizer model: a non-nil model overrides Manager.Model
// for this call only (Manager.Model is never mutated); nil falls back to
// Manager.Model, and errNoModel is returned when both are nil.
func (m *Manager) CompactWithSummaryBudgetForUserModel(ctx context.Context, msgs []*messages.Message, maxInputTokens int, userID int64, model llms.Model) (string, string, error) {
	var live []*messages.Message
	for _, msg := range msgs {
		if msg != nil {
			live = append(live, msg)
		}
	}
	if len(live) == 0 {
		return "", "", nil
	}
	summary, err := m.SummarizeOnlyForUserModel(ctx, live, maxInputTokens, userID, model)
	if err != nil {
		return "", "", err
	}
	rel, err := m.SaveSummaryForUser(summary, len(live), userID)
	if err != nil {
		return "", "", err
	}
	m.prune(userID)
	return rel, strings.TrimSpace(summary), nil
}

// effectiveModel resolves the summarizer model for one call: the per-call
// model wins, otherwise Manager.Model. Never mutates Manager.Model.
func (m *Manager) effectiveModel(model llms.Model) llms.Model {
	if model != nil {
		return model
	}
	return m.Model
}

// SummarizeOnlyForUser generates a summary without saving or pruning any
// file (userID is currently unused for generation; kept for symmetry).
func (m *Manager) SummarizeOnlyForUser(ctx context.Context, msgs []*messages.Message, maxInputTokens int, userID int64) (string, error) {
	return m.SummarizeOnlyForUserModel(ctx, msgs, maxInputTokens, userID, nil)
}

// SummarizeOnlyForUserModel is SummarizeOnlyForUser with a per-call model
// override (see CompactWithSummaryBudgetForUserModel).
func (m *Manager) SummarizeOnlyForUserModel(ctx context.Context, msgs []*messages.Message, maxInputTokens int, userID int64, model llms.Model) (string, error) {
	var live []*messages.Message
	for _, msg := range msgs {
		if msg != nil {
			live = append(live, msg)
		}
	}
	if len(live) == 0 {
		return "", nil
	}
	eff := m.effectiveModel(model)
	if eff == nil {
		return "", errNoModel
	}
	return m.summarize(ctx, live, maxInputTokens, eff)
}

// SaveSummaryForUser writes summary into the user's context dir and returns
// the workspace-relative path (memory/context/<userID>/<name>.md, or
// memory/context/<name>.md for userID 0).
func (m *Manager) SaveSummaryForUser(summary string, msgCount int, userID int64) (string, error) {
	return m.saveSummary(summary, msgCount, userID)
}

// Compact summarizes msgs and returns the saved summary path. For callers that
// also need the summary text, use CompactWithSummary.
func (m *Manager) Compact(ctx context.Context, msgs []*messages.Message) (string, error) {
	rel, _, err := m.CompactWithSummary(ctx, msgs)
	return rel, err
}

const summaryNudge = "Your previous response did not include any recognized summary headings. Return ONLY the structured summary using these headings: ## Objective, ## Requirements, ## Decisions, ## Work State (### Completed, ### Active, ### Blocked), ## Next Move, ## Relevant Files, ## Important Context. Omit sections that do not apply. Do not include preamble or commentary."

func trimBlankEdges(lines []string) []string {
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

func parseSummaryHeading(line string) (level int, text string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "#") {
		return 0, "", false
	}
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	if n > 3 {
		return 0, "", false
	}
	rest := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t[n:]), "#"))
	if rest == "" {
		return 0, "", false
	}
	return n, rest, true
}

func normalizeHeadingKey(text string) string {
	s := strings.ToLower(strings.TrimSpace(text))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.TrimRight(s, ":.")
	return strings.Join(strings.Fields(s), " ")
}

// normalizeSummary rebuilds a model summary into the canonical sections.
// Headings are matched case-insensitively and legacy headings are mapped
// (# goal -> Objective, # complete -> Work State/Completed,
// # next-move -> Next Move, # relevant-file -> Relevant Files,
// ## Additional Context -> Important Context). It returns false when no
// recognized heading is present. Missing sections get "- (none)"
// placeholder content ("1. (none)" for Next Move); unknown sections are
// appended under Important Context.
func normalizeSummary(out string) (string, bool) {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return "", false
	}
	var objective, requirements, decisions, completed, active, blocked, nextMove, relevantFiles, important []string
	var unknownBlocks []string
	var curUnknown []string
	recognized := false
	kind := ""
	flushUnknown := func() {
		if len(curUnknown) > 0 {
			if b := trimBlankEdges(curUnknown); len(b) > 0 {
				unknownBlocks = append(unknownBlocks, strings.Join(b, "\n"))
			}
			curUnknown = nil
		}
	}
	add := func(line string) {
		switch kind {
		case "objective":
			objective = append(objective, line)
		case "requirements":
			requirements = append(requirements, line)
		case "decisions":
			decisions = append(decisions, line)
		case "completed":
			completed = append(completed, line)
		case "active", "workstate":
			// Content directly under ## Work State (no ### yet) counts as Active.
			active = append(active, line)
		case "blocked":
			blocked = append(blocked, line)
		case "nextmove":
			nextMove = append(nextMove, line)
		case "relevantfiles":
			relevantFiles = append(relevantFiles, line)
		case "important":
			important = append(important, line)
		case "unknown":
			curUnknown = append(curUnknown, line)
		}
	}
	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimRight(rawLine, " \t\r")
		level, text, isHeading := parseSummaryHeading(line)
		if !isHeading {
			add(line)
			continue
		}
		key := normalizeHeadingKey(text)
		if level == 3 {
			switch key {
			case "completed", "complete":
				flushUnknown()
				kind, recognized = "completed", true
			case "active":
				flushUnknown()
				kind, recognized = "active", true
			case "blocked":
				flushUnknown()
				kind, recognized = "blocked", true
			default:
				flushUnknown()
				kind = "unknown"
				curUnknown = append(curUnknown, line)
			}
			continue
		}
		switch key {
		case "objective", "goal":
			flushUnknown()
			kind, recognized = "objective", true
		case "requirements", "requirement":
			flushUnknown()
			kind, recognized = "requirements", true
		case "decisions", "decision":
			flushUnknown()
			kind, recognized = "decisions", true
		case "work state", "workstate", "work-state":
			flushUnknown()
			kind, recognized = "workstate", true
		case "completed", "complete":
			flushUnknown()
			kind, recognized = "completed", true
		case "active":
			flushUnknown()
			kind, recognized = "active", true
		case "blocked":
			flushUnknown()
			kind, recognized = "blocked", true
		case "next move", "next-move", "next steps", "next step":
			flushUnknown()
			kind, recognized = "nextmove", true
		case "relevant files", "relevant file", "relevant-file", "relevant-files", "files":
			flushUnknown()
			kind, recognized = "relevantfiles", true
		case "important context", "additional context":
			flushUnknown()
			kind, recognized = "important", true
		default:
			flushUnknown()
			kind = "unknown"
			curUnknown = append(curUnknown, line)
		}
	}
	flushUnknown()
	if !recognized {
		return "", false
	}
	section := func(body []string, placeholder string) string {
		body = trimBlankEdges(body)
		if len(body) == 0 {
			return placeholder
		}
		return strings.Join(body, "\n")
	}
	importantBody := trimBlankEdges(append([]string{}, important...))
	if len(unknownBlocks) > 0 {
		if len(importantBody) > 0 {
			importantBody = append(importantBody, "")
		}
		importantBody = append(importantBody, strings.Join(unknownBlocks, "\n\n"))
	}
	workState := "## Work State\n### Completed\n" + section(completed, "- (none)") +
		"\n### Active\n" + section(active, "- (none)") +
		"\n### Blocked\n" + section(blocked, "- (none)")
	parts := []string{
		"## Objective\n" + section(objective, "- (none)"),
		"## Requirements\n" + section(requirements, "- (none)"),
		"## Decisions\n" + section(decisions, "- (none)"),
		workState,
		"## Next Move\n" + section(nextMove, "1. (none)"),
		"## Relevant Files\n" + section(relevantFiles, "- (none)"),
		"## Important Context\n" + section(importantBody, "- (none)"),
	}
	return strings.Join(parts, "\n\n") + "\n", true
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
)

func summaryIsUpdate(msgs []*messages.Message) bool {
	for _, m := range msgs {
		if m != nil && strings.Contains(m.Text(), PreviousSummaryPrefix) {
			return true
		}
	}
	return CheckpointSummary(msgs) != ""
}

// buildSummaryRequest builds one structured message per transcript message
// (assistant -> AI, everything else -> human; system-role messages are
// skipped except pinned goal/previous-summary) followed by a final human
// message with the summary instruction. It also returns the token estimate
// tokens.Count(instruction + joined part texts) for the level/budget loop.
func buildSummaryRequest(msgs []*messages.Message, level, budget int, instruction string) ([]llms.MessageContent, int) {
	entries := selectedTranscriptEntries(msgs, level, budget, instruction)
	req := make([]llms.MessageContent, 0, len(entries)+1)
	var texts []string
	for _, e := range entries {
		if e.msg == nil {
			continue
		}
		text := strings.TrimSpace(e.text)
		if text == "" {
			continue
		}
		role := llms.ChatMessageTypeHuman
		if e.msg.Role == "system" {
			if !strings.HasPrefix(text, PinnedGoalPrefix) && !strings.HasPrefix(text, PreviousSummaryPrefix) {
				continue
			}
		} else if e.msg.Role == "assistant" {
			role = llms.ChatMessageTypeAI
		}
		req = append(req, llms.MessageContent{
			Role:  role,
			Parts: []llms.ContentPart{llms.TextContent{Text: text}},
		})
		texts = append(texts, text)
	}
	req = append(req, llms.MessageContent{
		Role:  llms.ChatMessageTypeHuman,
		Parts: []llms.ContentPart{llms.TextContent{Text: instruction}},
	})
	return req, tokens.Count(instruction + strings.Join(texts, "\n\n"))
}

// summarize calls model (non-streaming) over the transcript as structured
// messages. If the model output has no recognized heading, it gets one
// nudge before failing closed. maxInputTokens > 0 shrinks the transcript
// before and after a context overflow error, so the summarizer request
// itself never has to be the largest one in the session. model is the
// already-resolved effective model for this call.
func (m *Manager) summarize(ctx context.Context, msgs []*messages.Message, maxInputTokens int, model llms.Model) (string, error) {
	if model == nil {
		model = m.Model
	}
	if model == nil {
		return "", errNoModel
	}
	instruction := summaryInstruction(summaryIsUpdate(msgs))
	level := 0
	req, est := buildSummaryRequest(msgs, level, maxInputTokens, instruction)
	if maxInputTokens > 0 {
		for level < transcriptOmitOldest && est > maxInputTokens {
			level++
			req, est = buildSummaryRequest(msgs, level, maxInputTokens, instruction)
		}
	}
	log.Printf("[memory] summarize level=%d tokens=%d budget=%d msgs=%d", level, est, maxInputTokens, len(msgs))

	out, err := m.generateSummary(ctx, model, req)
	for err != nil && level < transcriptOmitOldest && looksLikeContextOverflow(err) {
		level++
		req, est = buildSummaryRequest(msgs, level, maxInputTokens, instruction)
		log.Printf("[memory] summarize retry level=%d tokens=%d after overflow: %v", level, est, err)
		out, err = m.generateSummary(ctx, model, req)
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "", errEmptySummary
	}
	if norm, ok := normalizeSummary(out); ok {
		return norm, nil
	}

	// One nudge, then fail closed (caller keeps history as-is).
	nudgeReq := make([]llms.MessageContent, 0, len(req)+2)
	nudgeReq = append(nudgeReq, req...)
	nudgeReq = append(nudgeReq,
		llms.MessageContent{Role: llms.ChatMessageTypeAI, Parts: []llms.ContentPart{llms.TextContent{Text: out}}},
		llms.MessageContent{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: summaryNudge}}},
	)
	resp2, err := model.GenerateContent(ctx, nudgeReq)
	if err != nil {
		return "", err
	}
	out2 := summaryText(resp2)
	if out2 == "" {
		return "", errEmptySummary
	}
	if norm, ok := normalizeSummary(out2); ok {
		return norm, nil
	}
	log.Printf("[memory] summary format invalid after nudge")
	return "", errInvalidSummary
}

// generateSummary asks model for a summary; it returns only the text so
// summarize can retry with a shorter transcript on context overflow.
func (m *Manager) generateSummary(ctx context.Context, model llms.Model, req []llms.MessageContent) (string, error) {
	resp, err := model.GenerateContent(ctx, req)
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

type transcriptEntry struct {
	msg  *messages.Message
	text string
}

// historyTextLevel flattens messages at the requested shortening level.
func historyTextLevel(msgs []*messages.Message, level, budget int) string {
	var sb strings.Builder
	for _, e := range selectedTranscriptEntries(msgs, level, budget, "") {
		sb.WriteString(e.msg.Role + ": " + e.text + "\n\n")
	}
	return sb.String()
}

// selectedTranscriptEntries returns the surviving messages at a shortening
// level with their textForSummary text. prompt seeds the token total used
// by the omit-oldest selection (the summary instruction for structured
// requests). budget > 0 lets the final level drop the oldest messages
// (after the pinned goal/previous summary) until the selection fits.
func selectedTranscriptEntries(msgs []*messages.Message, level, budget int, prompt string) []transcriptEntry {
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
		total := tokens.Count(prompt)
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

	var entries []transcriptEntry
	for _, i := range selected {
		m := msgs[i]
		if m == nil {
			continue
		}
		text := textForSummary(m, level, clip)
		if strings.TrimSpace(text) == "" {
			continue
		}
		entries = append(entries, transcriptEntry{msg: m, text: text})
	}
	return entries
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
					// Full level keeps a wide middle-clipped slice so the
					// summarizer can still read (already-truncated) tool
					// evidence; only the budget fallback levels narrow it.
					limit := 4000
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
func (m *Manager) Latest() string { return m.LatestForUser(0) }

// LatestForUser returns the newest summary for a user ("" when none). Only
// that user's dir is read — never the shared parent/global dir for nonzero.
func (m *Manager) LatestForUser(userID int64) string { return findLatest(m.ContextDirForUser(userID)) }

// LatestSummary reads the newest *.md summary in <workspace>/memory/context.
func LatestSummary(workspace string) string { return LatestSummaryForUser(workspace, 0) }

// LatestSummaryForUser reads the newest *.md summary for a user: userID 0
// uses <workspace>/memory/context, others <workspace>/memory/context/<userID>.
// Newest means highest filename (YYYY-MM-DD_HH-MM-SS sort lexicographically),
// not ModTime, so copies and clock skew cannot reorder history. The machine
// header prepended by saveSummary is stripped to save prompt tokens.
func LatestSummaryForUser(workspace string, userID int64) string {
	dir := filepath.Join(workspace, "memory", "context")
	if userID != 0 {
		dir = filepath.Join(dir, strconv.FormatInt(userID, 10))
	}
	return findLatest(dir)
}

// findLatest reads the newest *.md summary file in dir ("" when none).
func findLatest(dir string) string {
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
func (m *Manager) saveSummary(summary string, msgCount int, userID int64) (string, error) {
	dir := m.ContextDirForUser(userID)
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
	if userID == 0 {
		return "memory/context/" + name, nil
	}
	return "memory/context/" + strconv.FormatInt(userID, 10) + "/" + name, nil
}

// prune deletes oldest files beyond MaxSummaries newest (best-effort).
// Old .json dumps (from before the summarize era) count toward the cap
// too so they age out naturally. Newest means highest filename, not ModTime.
func (m *Manager) prune(userID int64) {
	dir := m.ContextDirForUser(userID)
	entries, err := os.ReadDir(dir)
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
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			log.Printf("[memory] prune %s: %v", name, err)
		}
	}
}
