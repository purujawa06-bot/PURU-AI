package goal

import (
	"context"
	"fmt"
	"strings"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/tmc/langchaingo/llms"
)

// Judge is the lenient wrapper kept for compatibility: it trusts the
// assistant final answer (requireEvidence=false).
func Judge(ctx context.Context, model llms.Model, objective, runtimeFacts, conversation, finalAnswer string) (JudgeResult, error) {
	return JudgeEvidence(ctx, model, objective, runtimeFacts, conversation, finalAnswer, false)
}

// JudgeEvidence reviews a goal. When requireEvidence is true the verdict
// must rest on evidence in the conversation (tool results, command output,
// file contents) and doubt resolves to "continue"; otherwise the assistant
// final answer is the primary source and doubt resolves to "done".
func JudgeEvidence(ctx context.Context, model llms.Model, objective, runtimeFacts, conversation, finalAnswer string, requireEvidence bool) (JudgeResult, error) {
	if model == nil {
		return JudgeResult{}, fmt.Errorf("goal judge model not configured")
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return JudgeResult{}, fmt.Errorf("empty objective")
	}
	if strings.TrimSpace(runtimeFacts) == "" {
		runtimeFacts = "(none)"
	}
	if strings.TrimSpace(conversation) == "" {
		conversation = "(empty)"
	}
	finalAnswer = strings.TrimSpace(finalAnswer)
	if finalAnswer == "" {
		finalAnswer = "(empty)"
	}
	evidenceRules := judgeTrustFinalRules
	if requireEvidence {
		evidenceRules = judgeEvidenceRules
	}
	prompt := fmt.Sprintf(judgePrompt, evidenceRules, escapeObjective(objective), runtimeFacts, conversation, finalAnswer)
	resp, err := model.GenerateContent(ctx, []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, prompt),
	}, llms.WithTemperature(0), llms.WithStreamingFunc(func(context.Context, []byte) error { return nil }),
		llms.WithTools([]llms.Tool{judgeTool()}),
		llms.WithToolChoice(llms.ToolChoice{Type: "function", Function: &llms.FunctionReference{Name: judgeToolName}}),
	)
	if err != nil {
		return JudgeResult{}, err
	}
	args, called := toolCallArguments(resp, judgeToolName)
	if !called {
		return JudgeResult{}, fmt.Errorf("invalid judge response: model did not call %s: %q", judgeToolName, truncate(responseText(resp), 200))
	}
	r, ok := ParseJudge(args)
	if !ok {
		return JudgeResult{}, fmt.Errorf("invalid judge response: %q", truncate(args, 200))
	}
	if r.Reason == "" {
		r.Reason = "No reason provided."
	}
	return r, nil
}

// judgeToolName is the forced function the reviewer must call with its verdict.
const judgeToolName = "submit_verdict"

func judgeTool() llms.Tool {
	return llms.Tool{Type: "function", Function: &llms.FunctionDefinition{
		Name:        judgeToolName,
		Description: "Submit the goal review verdict. Call exactly once.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"verdict": map[string]any{
					"type":        "string",
					"description": "One of done, continue, blocked, paused",
					"enum":        []string{"done", "continue", "blocked", "paused"},
				},
				"reason":    map[string]any{"type": "string", "description": "Short justification for the verdict"},
				"next_step": map[string]any{"type": "string", "description": "What the agent should do next (only for continue)"},
			},
			"required": []string{"verdict", "reason"},
		},
	}}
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

func responseText(resp *llms.ContentResponse) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	return strings.TrimSpace(resp.Choices[0].Content)
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// clipMiddleRunes keeps the first half and last half of s (max runes of the
// original in total) joined by a truncation marker, so both the start and
// the tail survive clipping. It is rune-safe.
func clipMiddleRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	head := max / 2
	tail := max - head
	return string(r[:head]) + "\n...[truncated]...\n" + string(r[len(r)-tail:])
}

// FormatConversation builds a compact conversation transcript for the judge.
// It includes tool calls and tool results because the judge must be able to
// see concrete evidence when present.
func FormatConversation(history []*messages.Message, userMessage string, assistantMessages []*messages.Message) string {
	var b strings.Builder
	writeMsg := func(role, text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if len([]rune(text)) > 2000 {
			text = clipMiddleRunes(text, 2000)
		}
		b.WriteString(role)
		b.WriteString(": ")
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	render := func(m *messages.Message) {
		if m == nil {
			return
		}
		switch m.Role {
		case "user", "assistant", "tool", "system":
			writeMsg(m.Role, messageTranscriptText(m))
		}
	}
	for _, m := range history {
		render(m)
	}
	if strings.TrimSpace(userMessage) != "" {
		writeMsg("user", userMessage)
	}
	for _, m := range assistantMessages {
		render(m)
	}
	s := strings.TrimSpace(b.String())
	if len([]rune(s)) > 12000 {
		r := []rune(s)
		s = string(r[len(r)-12000:])
		s = "...[truncated]\n" + s
	}
	return s
}

func messageTranscriptText(m *messages.Message) string {
	if m == nil {
		return ""
	}
	if !messages.IsParts(m) {
		return m.Text()
	}
	var parts []string
	for _, p := range messages.ContentParts(m) {
		switch p.Type() {
		case "text":
			if t := strings.TrimSpace(p.Text()); t != "" {
				parts = append(parts, t)
			}
		case "tool-call":
			if t := strings.TrimSpace(p.ToolCallText()); t != "" {
				parts = append(parts, "[tool-call] "+t)
			}
		case "tool-result":
			name := strings.TrimSpace(p.Str("toolName"))
			out := strings.TrimSpace(p.ResultText())
			if len([]rune(out)) > 1000 {
				out = clipMiddleRunes(out, 1000)
			}
			if name != "" {
				parts = append(parts, "[tool-result "+name+"] "+out)
			} else if out != "" {
				parts = append(parts, "[tool-result] "+out)
			}
		}
	}
	if len(parts) == 0 {
		return m.Text()
	}
	return strings.Join(parts, "\n")
}
