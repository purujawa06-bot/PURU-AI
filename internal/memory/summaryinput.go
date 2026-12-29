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

// toolCallArguments returns the JSON arguments of the first tool call named
// name in resp (any choice), or false when the model did not call it.
func toolCallArguments(resp *llms.ContentResponse, name string) (string, bool) {
	if resp == nil {
		return "", false
	}
	match := func(fc *llms.FunctionCall) (string, bool) {
		if fc == nil || !strings.EqualFold(strings.TrimSpace(fc.Name), name) {
			return "", false
		}
		args := strings.TrimSpace(fc.Arguments)
		return args, args != ""
	}
	for _, ch := range resp.Choices {
		if ch == nil {
			continue
		}
		for _, tc := range ch.ToolCalls {
			if args, ok := match(tc.FunctionCall); ok {
				return args, true
			}
		}
		if args, ok := match(ch.FuncCall); ok {
			return args, true
		}
	}
	return "", false
}

// summaryToolArgs is the submit_summary tool call argument shape.
type summaryToolArgs struct {
	Objective        string `json:"objective"`
	Requirements     string `json:"requirements"`
	Decisions        string `json:"decisions"`
	Active           string `json:"active"`
	Blocked          string `json:"blocked"`
	Completed        string `json:"completed"`
	NextMove         string `json:"next_move"`
	RelevantFiles    string `json:"relevant_files"`
	ImportantContext string `json:"important_context"`
}

// summaryFromToolArgs converts submit_summary JSON arguments into the
// canonical markdown checkpoint via normalizeSummary. It returns false for
// invalid JSON or when every field is empty.
func summaryFromToolArgs(args string) (string, bool) {
	var a summaryToolArgs
	if json.Unmarshal([]byte(strings.TrimSpace(args)), &a) != nil {
		return "", false
	}
	var b strings.Builder
	any := false
	add := func(heading, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		any = true
		b.WriteString(heading + "\n" + strings.TrimSpace(value) + "\n\n")
	}
	add("## Objective", a.Objective)
	add("## Requirements", a.Requirements)
	add("## Decisions", a.Decisions)
	if strings.TrimSpace(a.Completed) != "" || strings.TrimSpace(a.Active) != "" || strings.TrimSpace(a.Blocked) != "" {
		any = true
		b.WriteString("## Work State\n")
		if strings.TrimSpace(a.Completed) != "" {
			b.WriteString("### Completed\n" + strings.TrimSpace(a.Completed) + "\n")
		}
		if strings.TrimSpace(a.Active) != "" {
			b.WriteString("### Active\n" + strings.TrimSpace(a.Active) + "\n")
		}
		if strings.TrimSpace(a.Blocked) != "" {
			b.WriteString("### Blocked\n" + strings.TrimSpace(a.Blocked) + "\n")
		}
		b.WriteString("\n")
	}
	add("## Next Move", a.NextMove)
	add("## Relevant Files", a.RelevantFiles)
	add("## Important Context", a.ImportantContext)
	if !any {
		return "", false
	}
	return normalizeSummary(b.String())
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
