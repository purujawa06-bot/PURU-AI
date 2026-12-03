package goal

import (
	"context"
	"fmt"
	"strings"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/tmc/langchaingo/llms"
)

func Classify(ctx context.Context, model llms.Model, currentGoal, currentStatus, userMessage string) (ClassifyResult, error) {
	if model == nil {
		return ClassifyResult{}, fmt.Errorf("goal classifier model not configured")
	}
	msg := strings.TrimSpace(userMessage)
	if msg == "" {
		return ClassifyResult{}, fmt.Errorf("empty user message")
	}
	current := strings.TrimSpace(currentGoal)
	status := strings.TrimSpace(currentStatus)
	if current == "" {
		current = "(none)"
		status = "none"
	}
	if status == "" {
		status = "none"
	}
	prompt := fmt.Sprintf(classifierPrompt, status, escapeObjective(current), escapeObjective(msg))
	resp, err := model.GenerateContent(ctx, []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, prompt),
	}, llms.WithTemperature(0))
	if err != nil {
		return ClassifyResult{}, err
	}
	text := responseText(resp)
	r, ok := ParseClassify(text)
	if !ok {
		return ClassifyResult{}, fmt.Errorf("invalid classifier response: %q", truncate(text, 200))
	}
	if r.Action == "keep" && current == "(none)" {
		r.Action = "new"
	}
	if r.Action != "clear" && strings.TrimSpace(r.Objective) == "" {
		if current != "(none)" && (status == StatusActive || status == "paused" || status == StatusBlocked) {
			r.Objective = currentGoal
			r.Action = "keep"
		} else {
			r.Objective = truncate(msg, 200)
			r.Action = "new"
		}
	}
	return r, nil
}

func Judge(ctx context.Context, model llms.Model, objective, conversation string) (JudgeResult, error) {
	if model == nil {
		return JudgeResult{}, fmt.Errorf("goal judge model not configured")
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return JudgeResult{}, fmt.Errorf("empty objective")
	}
	if strings.TrimSpace(conversation) == "" {
		conversation = "(empty)"
	}
	prompt := fmt.Sprintf(judgePrompt, escapeObjective(objective), conversation)
	resp, err := model.GenerateContent(ctx, []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, prompt),
	}, llms.WithTemperature(0))
	if err != nil {
		return JudgeResult{}, err
	}
	text := responseText(resp)
	r, ok := ParseJudge(text)
	if !ok {
		return JudgeResult{}, fmt.Errorf("invalid judge response: %q", truncate(text, 200))
	}
	if r.Reason == "" {
		r.Reason = "No reason provided."
	}
	return r, nil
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

// FormatConversation builds a compact conversation transcript for the judge.
func FormatConversation(history []*messages.Message, userMessage string, assistantMessages []*messages.Message) string {
	var b strings.Builder
	writeMsg := func(role, text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if len([]rune(text)) > 2000 {
			r := []rune(text)
			text = string(r[:2000]) + "\n...[truncated]"
		}
		b.WriteString(role)
		b.WriteString(": ")
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	for _, m := range history {
		if m == nil {
			continue
		}
		switch m.Role {
		case "user":
			writeMsg("user", m.Text())
		case "assistant":
			writeMsg("assistant", m.Text())
		case "tool":
			writeMsg("tool", m.Text())
		}
	}
	if strings.TrimSpace(userMessage) != "" {
		writeMsg("user", userMessage)
	}
	for _, m := range assistantMessages {
		if m == nil {
			continue
		}
		if m.Role == "assistant" {
			writeMsg("assistant", m.Text())
		} else if m.Role == "tool" {
			writeMsg("tool", m.Text())
		}
	}
	s := strings.TrimSpace(b.String())
	if len([]rune(s)) > 12000 {
		r := []rune(s)
		s = string(r[len(r)-12000:])
		s = "...[truncated]\n" + s
	}
	return s
}
