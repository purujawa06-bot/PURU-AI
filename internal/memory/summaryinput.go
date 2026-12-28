package memory

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/tokens"
)

// summaryCallOptions always streams: a non-streaming request with a slow reply
// is cut by gateway buffering timeouts.
func summaryCallOptions(extra ...llms.CallOption) []llms.CallOption {
	return append(extra, llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }))
}

// partialError is implemented by errors of a stream cut mid-reply.
type partialError interface{ PartialText() string }

func isCutStream(err error) bool {
	var cut partialError
	return errors.As(err, &cut)
}

// salvageSummary accepts a cut reply when Next Move was fully received,
// i.e. another section started after it. XML summaries additionally require
// <objective> and a closed <next_move>; the returned text is the normalized
// markdown checkpoint (incomplete trailing elements are omitted).
func salvageSummary(err error) (string, bool) {
	var cut partialError
	if !errors.As(err, &cut) {
		return "", false
	}
	text := cut.PartialText()
	if indexFold(text, "<objective") >= 0 {
		end := indexFold(text, "</next_move>")
		if end < 0 {
			end = indexFold(text, "</nextmove>")
		}
		if end < 0 || xmlElement(text, "objective") == "" || firstXML(text, "next_move", "nextmove", "next-move") == "" {
			return "", false
		}
		if !containsAnyFold(text[end:], "<work_state", "<relevant_files", "<important_context", "<decisions", "<requirements") {
			return "", false
		}
		return parseXMLSummary(text)
	}
	i := strings.Index(text, "## Next Move")
	if i < 0 || !strings.Contains(text[:i], "## Objective") || !strings.Contains(text[i:], "\n## ") {
		return "", false
	}
	// Drop the last, incomplete line.
	return text[:strings.LastIndex(text, "\n")], true
}

// indexFold is strings.Index with a case-insensitive needle (already lower-case).
func indexFold(s, needleLower string) int {
	return strings.Index(strings.ToLower(s), needleLower)
}

func containsAnyFold(s string, needlesLower ...string) bool {
	lower := strings.ToLower(s)
	for _, n := range needlesLower {
		if strings.Contains(lower, n) {
			return true
		}
	}
	return false
}

// xmlElement returns the text of the first complete <name>...</name> element
// in text (attributes and case tolerated), or "" when absent/unclosed.
func xmlElement(text, name string) string {
	re := regexp.MustCompile(`(?is)<` + regexp.QuoteMeta(name) + `\b[^>]*>(.*?)</` + regexp.QuoteMeta(name) + `\s*>`)
	m := re.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(m[1]))
}

func firstXML(text string, names ...string) string {
	for _, n := range names {
		if v := xmlElement(text, n); v != "" {
			return v
		}
	}
	return ""
}

// parseXMLSummary extracts the <summary>...</summary> document from a model
// reply — discarding any conversational text before/after it — and converts
// it to the canonical markdown checkpoint via normalizeSummary.
func parseXMLSummary(out string) (string, bool) {
	scope := out
	if i := indexFold(scope, "<summary"); i >= 0 {
		scope = scope[i:]
		if j := indexFold(scope, "</summary>"); j >= 0 {
			scope = scope[:j]
		}
	} else if indexFold(scope, "<objective") < 0 {
		return "", false
	}
	fields := []struct{ heading, value string }{
		{"## Objective", firstXML(scope, "objective", "goal")},
		{"## Requirements", firstXML(scope, "requirements", "requirement")},
		{"## Decisions", firstXML(scope, "decisions", "decision")},
	}
	var b strings.Builder
	any := false
	for _, f := range fields {
		if f.value != "" {
			any = true
			b.WriteString(f.heading + "\n" + f.value + "\n\n")
		}
	}
	completed := xmlElement(scope, "completed")
	active := xmlElement(scope, "active")
	blocked := xmlElement(scope, "blocked")
	if completed != "" || active != "" || blocked != "" {
		any = true
		b.WriteString("## Work State\n")
		if completed != "" {
			b.WriteString("### Completed\n" + completed + "\n")
		}
		if active != "" {
			b.WriteString("### Active\n" + active + "\n")
		}
		if blocked != "" {
			b.WriteString("### Blocked\n" + blocked + "\n")
		}
		b.WriteString("\n")
	}
	for _, f := range []struct{ heading, value string }{
		{"## Next Move", firstXML(scope, "next_move", "nextmove", "next-move")},
		{"## Relevant Files", firstXML(scope, "relevant_files", "relevantfiles", "relevant-files", "files")},
		{"## Important Context", firstXML(scope, "important_context", "importantcontext", "important")},
	} {
		if f.value != "" {
			any = true
			b.WriteString(f.heading + "\n" + f.value + "\n\n")
		}
	}
	if !any {
		return "", false
	}
	return normalizeSummary(b.String())
}

// normalizeSummaryAny accepts the XML summary format (preferred) and falls
// back to the legacy markdown headings for backward compatibility.
func normalizeSummaryAny(out string) (string, bool) {
	if norm, ok := parseXMLSummary(out); ok {
		return norm, true
	}
	return normalizeSummary(out)
}

// stripWorkspaceDocs removes the contents of the injected workspace .md files
// from tool calls and results: the system prompt already carries them.
// Input messages are not modified.
func (m *Manager) stripWorkspaceDocs(msgs []*messages.Message) []*messages.Message {
	docs := map[string]bool{}
	for _, f := range m.injectedWorkspaceFiles() {
		docs[filepath.Clean(f.path)] = true
	}
	field := func(p messages.Part, key string) string {
		var s string
		_ = json.Unmarshal(p[key], &s)
		return s
	}
	omitted, _ := json.Marshal(map[string]any{"type": "text", "value": "[omitted: already in system prompt]"})
	ids := map[string]bool{}
	out := make([]*messages.Message, 0, len(msgs))
	for _, msg := range msgs {
		if !messages.IsParts(msg) {
			out = append(out, msg)
			continue
		}
		parts := messages.ContentParts(msg)
		next := make([]messages.Part, len(parts))
		changed := false
		for i, p := range parts {
			next[i] = p
			id := field(p, "toolCallId")
			var key string
			var value json.RawMessage
			switch p.Type() {
			case "tool-call":
				var in struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal(p["input"], &in)
				if in.Path == "" || !docs[filepath.Clean(in.Path)] {
					delete(ids, id)
					continue
				}
				ids[id] = true
				key = "input"
				value, _ = json.Marshal(map[string]string{"path": in.Path})
			case "tool-result":
				if !ids[id] {
					continue
				}
				key, value = "output", omitted
			default:
				continue
			}
			c := messages.Part{}
			for k, v := range p {
				c[k] = v
			}
			c[key] = value
			next[i], changed = c, true
		}
		if changed {
			cp := *msg
			messages.SetContentParts(&cp, next)
			msg = &cp
		}
		out = append(out, msg)
	}
	return out
}

// focusRecent keeps what is being worked on when the transcript exceeds
// budget: pinned goal, previous summary, the latest user request and the
// newest messages that fit.
func focusRecent(msgs []*messages.Message, budget int) []*messages.Message {
	clip := func(s string, n int) string {
		if len(s) > n {
			return s[:n]
		}
		return s
	}
	cost := make([]int, len(msgs))
	total, lastUser := 0, -1
	keep := make([]bool, len(msgs))
	used := 0
	for i, m := range msgs {
		if m == nil {
			continue
		}
		cost[i] = tokens.Count(textForSummary(m, transcriptClip, clip))
		total += cost[i]
		text := strings.TrimSpace(m.Text())
		if strings.HasPrefix(text, PinnedGoalPrefix) || strings.HasPrefix(text, PreviousSummaryPrefix) {
			keep[i], used = true, used+cost[i]
		} else if m.Role == "user" && text != "" {
			lastUser = i
		}
	}
	if total <= budget {
		return msgs
	}
	if lastUser >= 0 {
		keep[lastUser], used = true, used+cost[lastUser]
	}
	// Leave room for the instruction.
	for i := len(msgs) - 1; i >= 0; i-- {
		if keep[i] {
			continue
		}
		if used+cost[i] > budget*9/10 {
			break
		}
		keep[i], used = true, used+cost[i]
	}
	var out []*messages.Message
	for i, m := range msgs {
		if keep[i] {
			out = append(out, m)
		}
	}
	return out
}
