// Background compaction of injected workspace .md files.
//
// AGENTS.md (or AGENT.md), SOUL.md, USER.md and memory/MEMORY.md are injected
// into every system prompt. Left alone they grow without bound (the agent
// appends facts to MEMORY.md, lessons to AGENTS.md) and tax every request.
// When a file passes the token trigger, MaybeStartFileCompactionAsync
// launches a background AI rewrite that condenses it toward the target size.
//
// Safety rails:
//   - Original kept as <file>.bak before any successful rewrite.
//   - A rewrite is only written when it is at least 25% smaller; empty or
//     insufficient results are dropped and the file is left untouched.
//   - USER.md rewrites must keep every "## " heading and every PLACEHOLDER
//     marker (profile progress depends on both); any file's PLACEHOLDER
//     count must be preserved. A leading YAML frontmatter block is carried
//     over verbatim and only the body is rewritten.
//   - If the file changed on disk while the model was rewriting, the result
//     is dropped instead of overwriting the newer edits.
//   - One attempt per unchanged size: a rejected attempt is not retried
//     until the file grows by more than 10% past the attempted size, and a
//     successful rewrite is not re-triggered until the file crosses the
//     trigger again.
package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/tokens"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

// fileTokenSig caches a file's token count keyed by its stat signature so
// unchanged files are not re-read and re-tokenized on every check.
type fileTokenSig struct {
	size    int64
	modTime time.Time
	tokens  int
}

// injectedFile is one workspace file injected into every system prompt.
type injectedFile struct {
	label string
	path  string
}

// injectedWorkspaceFiles lists the .md files the prompt injects on every
// request: the agent definition, soul, user profile and long-term memory.
func (m *Manager) injectedWorkspaceFiles() []injectedFile {
	if m == nil || strings.TrimSpace(m.Workspace) == "" {
		return nil
	}
	agentsPath := workspace.AgentsPath(m.Workspace)
	return []injectedFile{
		{label: filepath.Base(agentsPath), path: agentsPath},
		{label: workspace.FileSoul, path: workspace.SoulPath(m.Workspace)},
		{label: workspace.FileUser, path: workspace.UserPath(m.Workspace)},
		{label: workspace.FileMemory, path: workspace.MemoryPath(m.Workspace)},
	}
}

// MaybeStartFileCompactionAsync checks the injected workspace .md files and,
// for each file larger than triggerTokens, starts a background AI rewrite
// condensing it toward targetTokens. It never blocks the caller: when no
// model resolves, nothing is oversized, or a rewrite for a file is already
// in flight (or was already attempted at this size), it returns immediately.
func (m *Manager) MaybeStartFileCompactionAsync(triggerTokens, targetTokens int, model llms.Model) {
	if m == nil || triggerTokens <= 0 {
		return
	}
	eff := m.effectiveModel(model)
	if eff == nil {
		return
	}
	for _, f := range m.injectedWorkspaceFiles() {
		n, content := m.fileTokens(f.path)
		if n <= triggerTokens {
			continue
		}
		if content == "" {
			// Cached size over the trigger but the bytes were not read on
			// this pass; read the snapshot the rewrite will be based on.
			b, err := os.ReadFile(f.path)
			if err != nil {
				continue
			}
			content = string(b)
			n = tokens.Count(content)
			if n <= triggerTokens {
				continue
			}
		}
		if isDefaultWorkspaceFile(f.label, content) {
			// Still byte-identical to the embedded seed: never compact a
			// pristine default, whatever the trigger is later set to.
			continue
		}
		if !m.beginFileCompact(f.path, n) {
			continue
		}
		log.Printf("[memory] file compact triggered %s: %d tokens > %d, rewriting in background toward %d", f.label, n, triggerTokens, targetTokens)
		go m.compactWorkspaceFile(f.label, f.path, content, n, targetTokens, eff)
	}
}

// isDefaultWorkspaceFile reports whether content is still byte-identical to
// the embedded seed for label (the files Ensure seeds on first run).
func isDefaultWorkspaceFile(label, content string) bool {
	switch label {
	case workspace.FileAgents, workspace.FileAgent:
		return content == workspace.DefaultAgentsMD
	case workspace.FileSoul:
		return content == workspace.DefaultSoulMD
	case workspace.FileUser:
		return content == workspace.DefaultUserMD
	case workspace.FileMemory:
		return content == workspace.DefaultMemoryMD
	}
	return false
}

// fileTokens returns the token count for path, reusing the stat-signature
// cache when the file is unchanged. Content is the file bytes only when they
// were actually read this pass ("" when the cached count was reused).
func (m *Manager) fileTokens(path string) (int, string) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, ""
	}
	m.fileCompactMu.Lock()
	if m.fileCompactSigs == nil {
		m.fileCompactSigs = map[string]fileTokenSig{}
	}
	if sig, ok := m.fileCompactSigs[path]; ok && sig.size == info.Size() && sig.modTime.Equal(info.ModTime()) {
		m.fileCompactMu.Unlock()
		return sig.tokens, ""
	}
	m.fileCompactMu.Unlock()

	b, err := os.ReadFile(path)
	if err != nil {
		return 0, ""
	}
	n := tokens.Count(string(b))
	m.fileCompactMu.Lock()
	m.fileCompactSigs[path] = fileTokenSig{size: info.Size(), modTime: info.ModTime(), tokens: n}
	m.fileCompactMu.Unlock()
	return n, string(b)
}

// beginFileCompact claims path for a background rewrite at token size n. It
// reports false when a rewrite is already running, or when the last attempt
// happened at a size within 10% of n (the file has not meaningfully changed
// since — retrying would just burn another model call).
func (m *Manager) beginFileCompact(path string, n int) bool {
	m.fileCompactMu.Lock()
	defer m.fileCompactMu.Unlock()
	if m.fileCompactActive == nil {
		m.fileCompactActive = map[string]bool{}
	}
	if m.fileCompactTried == nil {
		m.fileCompactTried = map[string]int{}
	}
	if m.fileCompactActive[path] {
		return false
	}
	if prev, ok := m.fileCompactTried[path]; ok && prev > 0 && n <= prev*11/10 {
		return false
	}
	m.fileCompactActive[path] = true
	m.fileCompactTried[path] = n
	return true
}

// endFileCompact releases path. A positive resultTokens (successful rewrite)
// becomes the new tried size so the just-written file is not re-triggered
// until it grows past the trigger again.
func (m *Manager) endFileCompact(path string, resultTokens int) {
	m.fileCompactMu.Lock()
	defer m.fileCompactMu.Unlock()
	delete(m.fileCompactActive, path)
	if resultTokens > 0 {
		if m.fileCompactTried == nil {
			m.fileCompactTried = map[string]int{}
		}
		m.fileCompactTried[path] = resultTokens
	}
}

// compactWorkspaceFile runs one background rewrite of a single injected
// file. original is the snapshot taken at trigger time; origTokens is its
// token count.
func (m *Manager) compactWorkspaceFile(label, path, original string, origTokens, targetTokens int, model llms.Model) {
	resultTokens := 0
	defer func() { m.endFileCompact(path, resultTokens) }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	fm, body := splitLeadingFrontmatter(original)
	req := []llms.MessageContent{
		{Role: llms.ChatMessageTypeSystem, Parts: []llms.ContentPart{llms.TextContent{Text: fileCompactInstruction(label, targetTokens)}}},
		{Role: llms.ChatMessageTypeHuman, Parts: []llms.ContentPart{llms.TextContent{Text: body}}},
	}
	resp, err := model.GenerateContent(ctx, req, summaryCallOptions(
		llms.WithTools([]llms.Tool{fileRewriteTool()}),
		llms.WithToolChoice(llms.ToolChoice{Type: "function", Function: &llms.FunctionReference{Name: fileRewriteToolName}}),
	)...)
	if err != nil {
		log.Printf("[memory] file compact %s failed: %v", label, err)
		return
	}
	args, ok := toolCallArguments(resp, fileRewriteToolName)
	if !ok {
		log.Printf("[memory] file compact %s rejected: %v", label, errNoFileRewriteToolCall)
		return
	}
	var parsed struct {
		Content string `json:"content"`
	}
	if json.Unmarshal([]byte(args), &parsed) != nil {
		log.Printf("[memory] file compact %s rejected: invalid %s arguments", label, fileRewriteToolName)
		return
	}
	out := stripCodeFence(parsed.Content)
	if strings.TrimSpace(out) == "" {
		log.Printf("[memory] file compact %s rejected: empty result", label)
		return
	}
	// Structure guards: USER.md section headings drive profile progress,
	// and PLACEHOLDER markers mark unfinished profile fields.
	if label == workspace.FileUser && countH2(out) != countH2(body) {
		log.Printf("[memory] file compact %s rejected: ## heading count changed (%d -> %d)", label, countH2(body), countH2(out))
		return
	}
	if want := countPlaceholders(body); want > 0 && countPlaceholders(out) != want {
		log.Printf("[memory] file compact %s rejected: PLACEHOLDER count changed (%d -> %d)", label, want, countPlaceholders(out))
		return
	}
	newContent := out
	if fm != "" {
		newContent = fm + "\n\n" + out
	}
	if !strings.HasSuffix(newContent, "\n") {
		newContent += "\n"
	}
	resultTokens = tokens.Count(newContent)
	if resultTokens <= 0 || resultTokens*4 > origTokens*3 {
		log.Printf("[memory] file compact %s rejected: %d -> %d tokens (need at least 25%% smaller)", label, origTokens, resultTokens)
		resultTokens = 0
		return
	}
	// The file may have been edited (by the user or the agent) while the
	// model was rewriting: never overwrite newer content with a stale
	// snapshot.
	current, err := os.ReadFile(path)
	if err != nil || string(current) != original {
		log.Printf("[memory] file compact %s aborted: file changed on disk during rewrite", label)
		resultTokens = 0
		return
	}
	if err := os.WriteFile(path+".bak", []byte(original), 0o644); err != nil {
		log.Printf("[memory] file compact %s failed writing backup: %v", label, err)
		resultTokens = 0
		return
	}
	if err := writeFileAtomic(path, newContent); err != nil {
		log.Printf("[memory] file compact %s failed writing result: %v", label, err)
		resultTokens = 0
		return
	}
	log.Printf("[memory] file compact %s done: %d -> %d tokens (original kept as %s.bak)", label, origTokens, resultTokens, label)
}

// fileRewriteToolName is the forced function the rewrite must call with the
// new file content.
const fileRewriteToolName = "submit_file_rewrite"

func fileRewriteTool() llms.Tool {
	return llms.Tool{Type: "function", Function: &llms.FunctionDefinition{
		Name:        fileRewriteToolName,
		Description: "Submit the rewritten markdown file content. Call exactly once with the full rewritten content.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"content": map[string]any{"type": "string", "description": "The full rewritten markdown content (no code fences)"},
			},
			"required": []string{"content"},
		},
	}}
}

// fileCompactInstruction is the system instruction for a file rewrite: keep
// every heading, instruction and fact, merge duplicates, drop filler.
func fileCompactInstruction(label string, targetTokens int) string {
	words := targetTokens * 3 / 4
	if words < 1 {
		words = 1
	}
	userRules := ""
	if label == workspace.FileUser {
		userRules = "\n- Keep every \"## \" section heading exactly as-is and in order, and keep every PLACEHOLDER line untouched."
	}
	return fmt.Sprintf(`You are compacting the workspace file %s, which is injected verbatim into an AI assistant's system prompt on every request. It has grown too large and must be rewritten shorter without losing meaning.

Rules:
- Preserve every heading (same text, same structure), every instruction, fact, preference, name, number, path, command and PLACEHOLDER marker from the original.
- Merge duplicate or overlapping entries; drop filler, repetition, and obsolete details. When two entries conflict, keep the newer/more specific one.
- Do not invent content that is not in the original. Keep the same language as the original.
- Aim for at most about %d tokens (roughly %d words) — noticeably shorter than the original.
- Submit the rewritten markdown only via submit_file_rewrite's content argument: no preamble, no explanation, no code fences outside the tool call.%s`, label, targetTokens, words, userRules)
}

// splitLeadingFrontmatter splits a leading YAML frontmatter block ("---"
// ... "---") from the body. Without a complete block it returns ("", content).
func splitLeadingFrontmatter(content string) (fm, body string) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", content
	}
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" || trimmed == "..." {
			return strings.Join(lines[:i+1], "\n"), strings.TrimLeft(strings.Join(lines[i+1:], "\n"), "\n")
		}
	}
	return "", content
}

// stripCodeFence removes a wrapping ``` fence when the model returned the
// markdown inside one despite instructions.
func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
}

// countH2 counts level-2 markdown headings ("## " line prefixes).
func countH2(s string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, "## ") {
			n++
		}
	}
	return n
}

// countPlaceholders counts case-insensitive PLACEHOLDER markers.
func countPlaceholders(s string) int {
	return strings.Count(strings.ToUpper(s), "PLACEHOLDER")
}

// writeFileAtomic writes content to path via a same-directory temp file and
// rename, so a crash mid-write never leaves a truncated file behind.
func writeFileAtomic(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
