package memory

import (
	"strings"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

const (
	// PinnedGoalPrefix marks the verbatim user goal in compaction transcripts.
	PinnedGoalPrefix = "PINNED USER GOAL (verbatim, do not narrow):\n"
	// PreviousSummaryPrefix marks the previous summary to merge during compaction.
	PreviousSummaryPrefix = "PREVIOUS SUMMARY (merge, keep completed facts):\n"
)

// TranscriptInput holds the pieces needed to build a compaction transcript.
type TranscriptInput struct {
	// Goal is an explicit user goal created via /goal (or the goal menu).
	// Compaction never invents one: when Goal is empty no pinned-goal
	// message is emitted and the summarizer derives ## Objective from the
	// previous summary plus the conversation itself.
	Goal        string
	PrevSummary string
	History     []*messages.Message
	UserMessage string
	Injected    []string
	Response    []*messages.Message
}

// BuildTranscript builds a deterministic compaction transcript. It pins the
// explicit /goal goal when present, includes the previous summary for merge,
// then appends history, the current user message, injected prompts, and the
// in-flight response messages verbatim (assistant text plus tool-call and
// tool-result parts, so the summarizer sees the same tool evidence —
// including already-truncated results — that the agent saw).
// Checkpoint messages in history are stripped; their summary is used as
// PreviousSummary fallback so compaction can merge incrementally.
func BuildTranscript(in TranscriptInput) []*messages.Message {
	goal := strings.TrimSpace(in.Goal)
	history := WithoutCheckpoint(in.History)
	prevSummary := strings.TrimSpace(in.PrevSummary)
	if prevSummary == "" {
		prevSummary = CheckpointSummary(in.History)
	}
	out := make([]*messages.Message, 0, len(history)+4+len(in.Injected)+len(in.Response))
	if goal != "" {
		m := &messages.Message{Role: "user"}
		messages.SetContentString(m, PinnedGoalPrefix+goal)
		out = append(out, m)
	}
	if prev := strings.TrimSpace(prevSummary); prev != "" {
		// No hard cap here: the summary level/budget loop bounds the request.
		m := &messages.Message{Role: "user"}
		messages.SetContentString(m, PreviousSummaryPrefix+prev)
		out = append(out, m)
	}
	out = append(out, history...)
	{
		m := &messages.Message{Role: "user"}
		messages.SetContentString(m, in.UserMessage)
		out = append(out, m)
	}
	for _, inj := range in.Injected {
		m := &messages.Message{Role: "user"}
		messages.SetContentString(m, inj)
		out = append(out, m)
	}
	for _, m := range in.Response {
		if m == nil {
			continue
		}
		switch m.Role {
		case "assistant", "tool", "user":
			// Preserve the message as-is (tool-call/tool-result parts
			// included); stripping to plain text would hide the tool
			// evidence the summarizer needs to judge what is done.
			out = append(out, m)
		}
	}
	return out
}

// EnsureGoalInHistory prepends a pinned goal message when not already present.
func EnsureGoalInHistory(history []*messages.Message, goal string) []*messages.Message {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return history
	}
	for _, m := range history {
		if m != nil && m.Role == "user" && strings.Contains(m.Text(), "PINNED USER GOAL") && strings.Contains(m.Text(), goal) {
			return history
		}
	}
	gm := &messages.Message{Role: "user"}
	messages.SetContentString(gm, PinnedGoalPrefix+goal)
	return append([]*messages.Message{gm}, history...)
}
