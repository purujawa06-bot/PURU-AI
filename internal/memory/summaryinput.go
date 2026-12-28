package memory

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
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

// salvageSummary accepts a cut reply when ## Next Move was fully received,
// i.e. another section started after it.
func salvageSummary(err error) (string, bool) {
	var cut partialError
	if !errors.As(err, &cut) {
		return "", false
	}
	text := cut.PartialText()
	i := strings.Index(text, "## Next Move")
	if i < 0 || !strings.Contains(text[:i], "## Objective") || !strings.Contains(text[i:], "\n## ") {
		return "", false
	}
	// Drop the last, incomplete line.
	return text[:strings.LastIndex(text, "\n")], true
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
