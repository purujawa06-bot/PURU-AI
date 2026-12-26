// Package ai implements the lightweight local tool-calling agent.
//
// Single model from config.json, 12 tools by default (read_file, write_file,
// list_dir, edit_file, append_file, grep, run_shell_command,
// telegram_sendfile, telegram_getuser, get_env, web_fetch, manage_schedule)
// plus opt-in web_search (13th, only when at least one web_search provider
// is ready in config.json), no
// fallback: one executor run per request, max iterations from config (default
// 500), pause between iterations from config (loop_delay_seconds, default 3s).
// Every model call streams, and API errors plus empty responses are retried
// up to 10x total (2s delay) per call — failed tools are never re-run because
// retries happen inside the model call, not the run.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/prompts"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/tools"

	ptp "github.com/purujawa06-bot/PuruToolsParser"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
	"github.com/purujawa06-bot/PURU-AI/internal/tokens"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

const (
	toolTimeout    = 330 * time.Second
	totalAgentTime = 20 * time.Minute
)

var errNoModel = errors.New("no AI model configured")

// reasoningClient is implemented by models that echo thinking-mode
// reasoning_content back to the provider.
type reasoningClient interface {
	llms.Model
	GenerateContentWithReasoning(ctx context.Context, messages []llms.MessageContent, reasonings []string, options ...llms.CallOption) (*llms.ContentResponse, error)
}

const stepLimitHint = "Step limit reached (max_iterations). Type `continue` to carry on."
const midRunCompactionHint = "Lanjutkan tugas sebelumnya. Konteks sudah diringkas otomatis karena batas token terlampaui; gunakan ringkasan di system prompt dan PINNED USER GOAL di bawah. Jangan ulangi langkah yang sudah selesai."

// Usage is the token usage of a single model round-trip.
type Usage struct {
	InputTokens  int
	OutputTokens int
	TotalTokens  int
}

func asInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// Tool is a registered tool implementation for a single request.
type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any
	Run         func(ctx context.Context, args map[string]any) (any, error)
}

// Agent owns model(s) + local workspace.
type Agent struct {
	Client   llms.Model
	Models   *ModelRegistry
	Config   *config.Config
	HTTP     *http.Client
	Telegram TelegramClient
	MCP      *mcp.Manager
	// ToolsBuild overrides tool construction (default BuildTools).
	ToolsBuild func(opts *ProcessOptions) (map[string]*Tool, error)
}

type ProcessOptions struct {
	ChatID int64
	// DeliveryChatID is where proactive/background notifications should be sent.
	// When zero, ChatID is used.
	DeliveryChatID int64
	// Channel is the origin channel (telegram, cli, schedule).
	Channel string
	// User is the Telegram requester (nil in CLI).
	User *TelegramUser
	// TaskGoal is the pinned original user request for this chat. It is preserved
	// across mid-run compactions and injected into summaries/continuations so the
	// agent does not drift to the last sub-step.
	TaskGoal string
	// Model selects a configured model alias for this request. Empty uses the
	// default model.
	Model string
	// OnTool fires synchronously on every tool call (live preview hook).
	OnTool func(name string, args map[string]any)
	// Compact summarizes history mid-run when token limit is exceeded.
	// It should persist the summary and return compacted history.
	Compact func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error)
	// CompactWithBudget is Compact with a target token size for the returned
	// history (0 = caller default). The agent lowers it across retries so a
	// compaction that still cannot fit shrinks instead of failing on a ratio
	// (parity with anomalyco/opencode's SHRINK_STEPS).
	CompactWithBudget func(ctx context.Context, msgs []*messages.Message, budget int) ([]*messages.Message, error)
	// OnCompacting is called when mid-run compaction starts/ends.
	OnCompacting func(start bool)
	// OnMidRunCompact is called before mid-run compaction (overflow or token-limit).
	// transcript carries recent conversation (history, current user message,
	// injected prompts, and assistant responses from the running segment) so the
	// callback can resolve context-dependent messages into a concrete goal.
	// It may create/update a goal and returns the objective to pin in the compacted context.
	OnMidRunCompact func(ctx context.Context, transcript []*messages.Message) string
	// InitProfile enables the explicit /init profile-setup preamble for this turn.
	// It is prepended to the model input only and never stored in history.
	InitProfile bool
	// Confirm asks the user to approve a sensitive action (e.g. MCP install).
	// Nil means no interactive confirmation is available.
	Confirm func(ctx context.Context, title, detail string) (bool, error)
}

type ProcessResult struct {
	Text                 string
	ResponseMessages     []*messages.Message
	TotalTokens          int
	LastStepUsage        Usage
	LastFinishReason     string
	InjectedUserMessages []string
	PersistHistory       []*messages.Message
}

type runResult struct {
	finalText            string
	responseMessages     []*messages.Message
	totalTokens          int
	lastStepUsage        Usage
	lastFinishReason     string
	hitStepLimit         bool
	injectedUserMessages []string
	needsCompaction      bool
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// toolResultText delegates to messages so the token counter and the request
// builder always interpret tool-result parts identically.
func toolResultText(p *messages.Part) string {
	return p.ResultText()
}

func responseFromSteps(steps []schema.AgentStep, reasoningByStep []string) []*messages.Message {
	if len(steps) == 0 {
		return nil
	}
	out := make([]*messages.Message, 0, 2*len(steps))
	for i := 0; i < len(steps); {
		j := i
		for j < len(steps) && steps[j].Action.Log == steps[i].Action.Log {
			j++
		}
		group := steps[i:j]
		var parts []messages.Part
		if reasoning := reasoningForStep(reasoningByStep, i); strings.TrimSpace(reasoning) != "" {
			parts = append(parts, messages.Part{
				"type": mustJSON("reasoning"),
				"text": mustJSON(reasoning),
			})
		}
		if ll := strings.TrimSpace(group[0].Action.Log); ll != "" {
			parts = append(parts, messages.Part{
				"type": mustJSON("text"),
				"text": mustJSON(ll),
			})
		}
		for _, s := range group {
			var input any
			if err := json.Unmarshal([]byte(s.Action.ToolInput), &input); err != nil {
				input = map[string]any{}
			}
			parts = append(parts, messages.Part{
				"type":       mustJSON("tool-call"),
				"toolCallId": mustJSON(s.Action.ToolID),
				"toolName":   mustJSON(s.Action.Tool),
				"input":      mustJSON(input),
			})
		}
		as := &messages.Message{Role: "assistant"}
		messages.SetContentParts(as, parts)
		// Keep as-is, including empty responses — do not prune, so the
		// tool-call/tool-result sequence can't hallucinate.
		out = append(out, as)
		for _, s := range group {
			toolMsg := &messages.Message{Role: "tool"}
			messages.SetContentParts(toolMsg, []messages.Part{{
				"type":       mustJSON("tool-result"),
				"toolCallId": mustJSON(s.Action.ToolID),
				"toolName":   mustJSON(s.Action.Tool),
				"output":     mustJSON(map[string]any{"type": "json", "value": parseObservation(s.Observation)}),
			}})
			out = append(out, toolMsg)
		}
		i = j
	}
	return out
}

func parseObservation(s string) any {
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		return v
	}
	return s
}

func reasoningForStep(reasoningByStep []string, idx int) string {
	if idx < 0 || idx >= len(reasoningByStep) {
		return ""
	}
	return reasoningByStep[idx]
}

func stepsFromValues(vals map[string]any) []schema.AgentStep {
	if raw, ok := vals["intermediateSteps"].([]schema.AgentStep); ok {
		return raw
	}
	return nil
}

func outputFromValues(vals map[string]any) string {
	s, _ := vals["output"].(string)
	return s
}

// langTool adapts a *Tool to langchaingo tools.Tool.
type langTool struct {
	name string
	desc string
	run  func(ctx context.Context, args map[string]any) (any, error)
}

func (t *langTool) Name() string        { return t.name }
func (t *langTool) Description() string { return t.desc }

func (t *langTool) Call(ctx context.Context, input string) (string, error) {
	args := map[string]any{}
	if err := json.Unmarshal([]byte(input), &args); err != nil {
		args["input"] = strings.TrimSpace(input)
	}
	val, runErr := t.run(ctx, args)
	if runErr != nil {
		val = errorResult(t.name, runErr)
	}
	val = normalizeToolOutput(t.name, val)
	b, err := json.Marshal(val)
	if err != nil {
		return `{"ok":false,"tool":"` + t.name + `","error":"failed to serialize tool output"}`, nil
	}
	return string(b), nil
}

func wrapTools(toolMap map[string]*Tool) []tools.Tool {
	out := make([]tools.Tool, 0, len(toolMap))
	for _, t := range toolMap {
		out = append(out, &langTool{name: t.Name, desc: t.Description, run: t.Run})
	}
	return out
}

// toFunctionDefinitions converts tools to OpenAI function definitions, ensuring
// every Parameters schema is a valid JSON object (strict OpenAI-compatible
// providers reject a null properties / parameters).
func toFunctionDefinitions(toolMap map[string]*Tool) []llms.FunctionDefinition {
	out := make([]llms.FunctionDefinition, 0, len(toolMap))
	for _, t := range toolMap {
		out = append(out, llms.FunctionDefinition{
			Name:        t.Name,
			Description: t.Description,
			Parameters:  sanitizeParams(t.Parameters),
		})
	}
	return out
}

// marshalFunctionDefinitions renders function definitions in the wire shape
// the OpenAI-compatible provider sends ({"type":"function","function":{...}})
// so token counting measures the same JSON the provider tokenizes.
func marshalFunctionDefinitions(fns []llms.FunctionDefinition) string {
	wire := make([]map[string]any, 0, len(fns))
	for _, fn := range fns {
		wire = append(wire, map[string]any{"type": "function", "function": fn})
	}
	b, _ := json.Marshal(wire)
	return string(b)
}

func sanitizeParams(p map[string]any) map[string]any {
	if p == nil {
		p = map[string]any{}
	}
	props, _ := p["properties"].(map[string]any)
	if props == nil {
		props = map[string]any{}
		p["properties"] = props
	}
	p["type"] = "object"
	return p
}

// requestAgent is the langchain Agent for one request.
type requestAgent struct {
	llm          llms.Model
	system       string
	history      []llms.ChatMessage
	tools        []tools.Tool
	functions    []llms.FunctionDefinition
	temperature  float64
	chatTemplate prompts.ChatPromptTemplate
	loopDelay    time.Duration
	plans        int
	chatKey      int64
	tokenLimit   int
	toolMap      map[string]*Tool
	protocol     *toolProtocol

	totalTokens      int
	lastUsage        Usage
	lastFinishReason string
	nextToolIDSeq    int
	reasoningByStep  []string
	lastReasoning    string
	consumedInjected []string
	needsCompaction  bool

	// Measured-anchor token counting (OpenCode-style): when the provider
	// reports prompt/input tokens, use them as the ground-truth anchor and
	// only estimate the delta of messages added since that measurement.
	// Falls back to pure estimation when usage is unavailable.
	anchorPromptTokens int
	anchorEstimate     int

	// toolTokens is the estimated size of the native function definitions
	// sent with every call (0 in text-protocol modes, where the tool
	// descriptions already ride inside the system prompt). The provider's
	// prompt-token anchor includes them, so estimates must too.
	toolTokens int
}

func newRequestAgent(model llms.Model, system string, history []*messages.Message, toolMap map[string]*Tool, protocol *toolProtocol, temperature float64, loopDelay time.Duration, chatKey int64, tokenLimit int) *requestAgent {
	conv := toChatHistory(history, protocol)
	if conv == nil {
		conv = []llms.ChatMessage{}
	}
	functions := toFunctionDefinitions(toolMap)
	toolTokens := 0
	if protocol == nil && len(functions) > 0 {
		toolTokens = tokens.Count(marshalFunctionDefinitions(functions))
	}
	return &requestAgent{
		llm:         model,
		system:      system,
		tools:       wrapTools(toolMap),
		functions:   functions,
		toolTokens:  toolTokens,
		temperature: temperature,
		history:     conv,
		loopDelay:   loopDelay,
		chatKey:     chatKey,
		tokenLimit:  tokenLimit,
		toolMap:     toolMap,
		protocol:    protocol,
		chatTemplate: prompts.NewChatPromptTemplate([]prompts.MessageFormatter{
			systemMessageFormatter(system),
			prompts.MessagesPlaceholder{VariableName: "chat_history"},
			prompts.NewHumanMessagePromptTemplate("{{.input}}", []string{"input"}),
			prompts.MessagesPlaceholder{VariableName: "agent_scratchpad"},
		}),
	}
}

func estimateMessageContentTokens(msgs []llms.MessageContent) int {
	total := 0
	for _, m := range msgs {
		total += 3 // message overhead
		for _, p := range m.Parts {
			switch v := p.(type) {
			case llms.TextContent:
				total += tokens.Count(v.Text)
			case llms.ToolCall:
				total += tokens.Count(v.ID)
				if v.FunctionCall != nil {
					total += tokens.Count(v.FunctionCall.Name)
					total += tokens.Count(v.FunctionCall.Arguments)
				}
			case llms.ToolCallResponse:
				total += tokens.Count(v.ToolCallID)
				total += tokens.Count(v.Name)
				total += tokens.Count(v.Content)
			default:
				if b, err := json.Marshal(v); err == nil {
					total += tokens.Count(string(b))
				}
			}
		}
	}
	return total
}

// contextTokens returns the best available context-size estimate for msgList.
// It uses the provider-reported prompt/input token count as a measured anchor
// and adds only the estimated delta of messages added since that measurement
// (OpenCode-style). When no usage anchor exists, it falls back to pure
// estimation. Native tool definitions are always included: the provider
// tokenizes them with every call, and so must we. This keeps compaction
// triggers accurate across SSE/streaming and non-stream JSON responses alike.
func (ra *requestAgent) contextTokens(msgList []llms.MessageContent) int {
	est := estimateMessageContentTokens(msgList) + ra.toolTokens
	if ra.anchorPromptTokens <= 0 {
		return est
	}
	delta := est - ra.anchorEstimate
	if delta < 0 {
		delta = 0
	}
	measured := ra.anchorPromptTokens + delta
	// Trust the larger signal so we never miss compaction when the estimate
	// grows (e.g. after context mutation not reflected in the anchor).
	if est > measured {
		return est
	}
	return measured
}

func (ra *requestAgent) Plan(
	ctx context.Context,
	intermediateSteps []schema.AgentStep,
	inputs map[string]string,
	options ...chains.ChainCallOption,
) ([]schema.AgentAction, *schema.AgentFinish, error) {
	// Sleep between loops (not before the first iteration); honor ctx cancel.
	if ra.plans > 0 && ra.loopDelay > 0 {
		sleepCtx(ctx, ra.loopDelay)
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
	}
	ra.plans++
	pv, err := ra.chatTemplate.FormatPrompt(map[string]any{
		"input":            inputs["input"],
		"chat_history":     ra.history,
		"agent_scratchpad": stepsToChatMessages(intermediateSteps, ra.reasoningByStep, ra.protocol),
	})
	if err != nil {
		return nil, nil, err
	}

	formatted := pv.Messages()
	msgList := make([]llms.MessageContent, 0, len(formatted))
	reasonings := make([]string, 0, len(formatted))
	for _, m := range formatted {
		reasoning := ""
		if am, ok := m.(llms.AIChatMessage); ok {
			reasoning = am.ReasoningContent
		}
		msgList = append(msgList, chatMessageToContent(m))
		reasonings = append(reasonings, reasoning)
	}

	if ra.chatKey != 0 {
		if notices := DrainBackgroundExecNotices(ra.chatKey); len(notices) > 0 {
			note := FormatBackgroundExecNotices(notices)
			msgList = append(msgList, chatMessageToContent(llms.HumanChatMessage{Content: note}))
			reasonings = append(reasonings, "")
		}
		if injected := DrainInjectedUserPrompts(ra.chatKey); len(injected) > 0 {
			for _, text := range injected {
				msgList = append(msgList, chatMessageToContent(llms.HumanChatMessage{Content: text}))
				reasonings = append(reasonings, "")
			}
			ra.consumedInjected = append(ra.consumedInjected, injected...)
		}
	}

	if ra.tokenLimit > 0 && ra.contextTokens(msgList) >= ra.tokenLimit {
		ra.needsCompaction = true
		return nil, &schema.AgentFinish{ReturnValues: map[string]any{"output": ""}}, nil
	}

	callOpts := []llms.CallOption{llms.WithStreamingFunc(noopStream)}
	if ra.temperature != 0 {
		callOpts = append(callOpts, llms.WithTemperature(ra.temperature))
	}
	if ra.protocol == nil && len(ra.functions) > 0 {
		callOpts = append(callOpts, llms.WithFunctions(ra.functions))
	}

	generate := func(ctx context.Context, mlist []llms.MessageContent, rlist []string) (*llms.ContentResponse, error) {
		call := func() (*llms.ContentResponse, error) {
			var r *llms.ContentResponse
			var gerr error
			if rc, ok := ra.llm.(reasoningClient); ok {
				r, gerr = rc.GenerateContentWithReasoning(ctx, mlist, rlist, callOpts...)
			} else {
				r, gerr = ra.llm.GenerateContent(ctx, mlist, callOpts...)
			}
			if gerr != nil {
				log.Printf("[ai] GenerateContent failed: %v", gerr)
				return nil, gerr
			}
			if r == nil || len(r.Choices) == 0 {
				log.Printf("[ai] model returned empty response")
				return nil, errors.New("empty model response")
			}
			return r, nil
		}
		var r *llms.ContentResponse
		for attempt := 1; ; attempt++ {
			var gerr error
			r, gerr = call()
			if gerr != nil {
				return nil, gerr
			}
			if responseHasFinalOutput(r) {
				break
			}
			// retryModel already retries API errors and totally empty payloads.
			// A reasoning-only payload is non-empty for summarizers but yields no
			// final answer here, so retry it with the same total attempt budget.
			if attempt >= maxAPIAttempts {
				log.Printf("[ai] model returned no final answer after %d attempts (finish_reason=%q)", attempt, r.Choices[0].StopReason)
				return nil, errEmptyModelResponse
			}
			log.Printf("[ai] empty final answer (finish_reason=%q, attempt=%d/%d) — retrying in %v", r.Choices[0].StopReason, attempt, maxAPIAttempts, apiRetryDelay)
			if !sleepOrDone(ctx, apiRetryDelay) {
				return nil, ctx.Err()
			}
		}
		ra.totalTokens += usageFromChoices(r)
		ra.lastUsage = lastUsageFrom(r)
		promptTokens := ra.lastUsage.InputTokens
		if promptTokens <= 0 && ra.lastUsage.TotalTokens > 0 && ra.lastUsage.OutputTokens > 0 {
			promptTokens = ra.lastUsage.TotalTokens - ra.lastUsage.OutputTokens
		}
		if promptTokens > 0 {
			ra.anchorPromptTokens = promptTokens
			ra.anchorEstimate = estimateMessageContentTokens(mlist) + ra.toolTokens
		}
		return r, nil
	}

	resp, err := generate(ctx, msgList, reasonings)
	if err != nil {
		return nil, nil, err
	}
	choice := resp.Choices[0]
	ra.lastFinishReason = choice.StopReason

	if ra.protocol != nil {
		outcome, perr := ra.protocol.ParseWithRetry(ctx, choice.Content, func(ctx context.Context, req ptp.RetryRequest) (string, error) {
			fbList := append([]llms.MessageContent(nil), msgList...)
			fbReasons := append([]string(nil), reasonings...)
			// Include the previous (bad) assistant output and the parser feedback.
			if strings.TrimSpace(req.PreviousOutput) != "" {
				fbList = append(fbList, chatMessageToContent(llms.AIChatMessage{Content: req.PreviousOutput}))
				fbReasons = append(fbReasons, "")
			}
			fbList = append(fbList, chatMessageToContent(llms.HumanChatMessage{Content: req.Feedback}))
			fbReasons = append(fbReasons, "")
			r, e := generate(ctx, fbList, fbReasons)
			if e != nil {
				return "", e
			}
			choice = r.Choices[0]
			ra.lastFinishReason = choice.StopReason
			return choice.Content, nil
		})
		if perr != nil && !ptp.IsExhausted(perr) {
			return nil, nil, perr
		}
		parsed := outcome.Result
		if parsed != nil && len(parsed.Calls) > 0 && (!parsed.HasErrors() || ra.protocol.engine.AllowPartial) {
			actions := make([]schema.AgentAction, 0, len(parsed.Calls))
			for _, tc := range parsed.Calls {
				actions = append(actions, schema.AgentAction{
					Tool:      tc.Name,
					ToolInput: tc.InputJSON(),
					ToolID:    ra.toolID(tc.ID),
					Log:       choice.Content,
				})
			}
			ra.recordReasoning(choice.ReasoningContent, len(intermediateSteps), len(actions))
			return actions, nil, nil
		}
		// No valid tool calls: treat as final text answer.
		finalText := strings.TrimSpace(choice.Content)
		if parsed != nil {
			if t := strings.TrimSpace(parsed.Text()); t != "" {
				finalText = t
			}
		}
		ra.lastReasoning = choice.ReasoningContent
		return nil, &schema.AgentFinish{
			ReturnValues: map[string]any{"output": finalText},
			Log:          choice.Content,
		}, nil
	}

	if len(choice.ToolCalls) > 0 {
		actions := make([]schema.AgentAction, 0, len(choice.ToolCalls))
		for _, tc := range choice.ToolCalls {
			actions = append(actions, schema.AgentAction{
				Tool:      tc.FunctionCall.Name,
				ToolInput: toolArgsJSON(tc.FunctionCall.Arguments),
				ToolID:    ra.toolID(tc.ID),
				Log:       choice.Content,
			})
		}
		ra.recordReasoning(choice.ReasoningContent, len(intermediateSteps), len(actions))
		return actions, nil, nil
	}
	if choice.FuncCall != nil {
		ra.recordReasoning(choice.ReasoningContent, len(intermediateSteps), 1)
		return []schema.AgentAction{{
			Tool:      choice.FuncCall.Name,
			ToolInput: toolArgsJSON(choice.FuncCall.Arguments),
			ToolID:    ra.toolID(""),
			Log:       choice.Content,
		}}, nil, nil
	}
	ra.lastReasoning = choice.ReasoningContent
	return nil, &schema.AgentFinish{
		ReturnValues: map[string]any{"output": choice.Content},
		Log:          choice.Content,
	}, nil
}

func (ra *requestAgent) recordReasoning(reasoning string, startIdx, nSteps int) {
	if nSteps <= 0 {
		return
	}
	for k := 0; k < nSteps; k++ {
		idx := startIdx + k
		for idx >= len(ra.reasoningByStep) {
			ra.reasoningByStep = append(ra.reasoningByStep, "")
		}
		ra.reasoningByStep[idx] = reasoning
	}
}

func usageFromChoices(resp *llms.ContentResponse) int {
	if resp == nil || len(resp.Choices) == 0 {
		return 0
	}
	return asInt(resp.Choices[0].GenerationInfo["TotalTokens"])
}

func lastUsageFrom(resp *llms.ContentResponse) Usage {
	if resp == nil || len(resp.Choices) == 0 {
		return Usage{}
	}
	return tokenUsageInfo(resp.Choices[0].GenerationInfo)
}

func tokenUsageInfo(gi map[string]any) Usage {
	return Usage{
		InputTokens:  asInt(gi["PromptTokens"]),
		OutputTokens: asInt(gi["CompletionTokens"]),
		TotalTokens:  asInt(gi["TotalTokens"]),
	}
}

func (ra *requestAgent) GetInputKeys() []string  { return []string{"input"} }
func (ra *requestAgent) GetOutputKeys() []string { return []string{"output"} }
func (ra *requestAgent) GetTools() []tools.Tool  { return ra.tools }

func (ra *requestAgent) toolID(id string) string {
	if strings.TrimSpace(id) != "" {
		return id
	}
	ra.nextToolIDSeq++
	return fmt.Sprintf("call_%d", ra.nextToolIDSeq)
}

func (a *Agent) maxSteps() int {
	if a.Config != nil && a.Config.MaxIterations > 0 {
		return a.Config.MaxIterations
	}
	return config.DefaultMaxIterations
}

func (a *Agent) temperature() float64 {
	if a.Config != nil {
		return a.Config.Model.EffectiveTemperature()
	}
	return config.DefaultTemperature
}

func (a *Agent) loopDelay() time.Duration {
	if a.Config != nil {
		return a.Config.LoopDelay()
	}
	return config.DefaultLoopDelaySeconds * time.Second
}

// sleepCtx sleeps d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (a *Agent) toolsFor(opts *ProcessOptions) (map[string]*Tool, error) {
	if a.ToolsBuild != nil {
		return a.ToolsBuild(opts)
	}
	return BuildTools(a, opts), nil
}

// DefaultModel returns the default model for background work (summaries, etc).
func (a *Agent) DefaultModel() llms.Model {
	return a.modelFor(nil)
}

// ModelFor returns the resolved model for the given options.
func (a *Agent) ModelFor(opts *ProcessOptions) llms.Model {
	return a.modelFor(opts)
}

func (a *Agent) modelFor(opts *ProcessOptions) llms.Model {
	if a == nil {
		return nil
	}
	if a.Models != nil {
		name := ""
		if opts != nil {
			name = opts.Model
		}
		m, _, _ := a.Models.Resolve(name)
		if m != nil {
			return m
		}
	}
	return a.Client
}

func (a *Agent) toolsMethodFor(opts *ProcessOptions) config.ToolsMethod {
	if a == nil || a.Models == nil {
		return config.ToolsNative
	}
	name := ""
	if opts != nil {
		name = opts.Model
	}
	m, _ := a.Models.ToolsMethodFor(name)
	return config.NormalizeToolsMethod(string(m))
}

func (a *Agent) toolProtocolFor(opts *ProcessOptions, toolMap map[string]*Tool) *toolProtocol {
	method := a.toolsMethodFor(opts)
	if method == config.ToolsNative {
		return nil
	}
	return newToolProtocol(method, toolMap)
}

// ToolProtocolPrompt returns the text tool-call protocol prompt for the given
// request, or empty string for native mode. Used for token accounting.
func (a *Agent) ToolProtocolPrompt(opts *ProcessOptions) string {
	if a == nil {
		return ""
	}
	toolMap, err := a.toolsFor(opts)
	if err != nil || len(toolMap) == 0 {
		return ""
	}
	p := a.toolProtocolFor(opts, toolMap)
	if p == nil {
		return ""
	}
	return p.SystemPrompt()
}

// ToolDefinitionsJSON returns the marshaled native tool definitions for the
// given request, or empty string in text-protocol modes. Used for token
// accounting: in native mode the definitions ride alongside the messages on
// every call and the provider bills tokens for them; in puru/morph mode the
// protocol prompt (see ToolProtocolPrompt) already carries them.
func (a *Agent) ToolDefinitionsJSON(opts *ProcessOptions) string {
	if a == nil {
		return ""
	}
	toolMap, err := a.toolsFor(opts)
	if err != nil || len(toolMap) == 0 {
		return ""
	}
	if a.toolProtocolFor(opts, toolMap) != nil {
		return ""
	}
	fns := toFunctionDefinitions(toolMap)
	if len(fns) == 0 {
		return ""
	}
	return marshalFunctionDefinitions(fns)
}

func (a *Agent) runOnce(ctx context.Context, system string, history []*messages.Message, userText string, opts *ProcessOptions, toolMap map[string]*Tool, protocol *toolProtocol) (*runResult, error) {
	llm := a.modelFor(opts)
	if llm == nil {
		return nil, errNoModel
	}
	maxSteps := a.maxSteps()
	chatKey := int64(0)
	if opts != nil {
		chatKey = opts.ChatID
	}
	tokenLimit := 0
	if a.Config != nil {
		modelName := ""
		if opts != nil {
			modelName = opts.Model
		}
		tokenLimit = a.Config.EffectiveHistoryTokenBudgetFor(modelName)
	}
	ra := newRequestAgent(llm, system, history, toolMap, protocol, a.temperature(), a.loopDelay(), chatKey, tokenLimit)

	executor := agents.NewExecutor(ra,
		agents.WithMaxIterations(maxSteps),
		agents.WithReturnIntermediateSteps(),
	)

	vals, runErr := executor.Call(ctx, map[string]any{"input": userText})

	res := &runResult{
		totalTokens:      ra.totalTokens,
		lastStepUsage:    ra.lastUsage,
		lastFinishReason: ra.lastFinishReason,
	}
	steps := stepsFromValues(vals)
	if len(steps) > maxSteps {
		res.hitStepLimit = true
	}
	res.responseMessages = responseFromSteps(steps, ra.reasoningByStep)
	res.injectedUserMessages = append([]string(nil), ra.consumedInjected...)

	if ra.needsCompaction {
		res.needsCompaction = true
		return res, nil
	}
	if errors.Is(runErr, agents.ErrNotFinished) {
		res.hitStepLimit = true
		return res, nil
	}
	if runErr != nil {
		return nil, runErr
	}

	res.finalText = strings.TrimSpace(outputFromValues(vals))
	if res.finalText != "" {
		m := &messages.Message{Role: "assistant"}
		if reasoning := strings.TrimSpace(ra.lastReasoning); reasoning != "" {
			messages.SetContentParts(m, []messages.Part{
				{"type": mustJSON("reasoning"), "text": mustJSON(reasoning)},
				{"type": mustJSON("text"), "text": mustJSON(res.finalText)},
			})
		} else {
			messages.SetContentString(m, res.finalText)
		}
		res.responseMessages = append(res.responseMessages, m)
	}
	return res, nil
}

const pinnedGoalPrefix = memory.PinnedGoalPrefix

func ensureGoalInHistory(history []*messages.Message, goal string) []*messages.Message {
	return memory.EnsureGoalInHistory(history, goal)
}

func (a *Agent) midRunTranscript(history []*messages.Message, userMessage string, injected []string, resp []*messages.Message, prevSummary string) []*messages.Message {
	return memory.BuildTranscript(memory.TranscriptInput{
		OmitGoal:    true,
		PrevSummary: prevSummary,
		History:     history,
		UserMessage: userMessage,
		Injected:    injected,
		Response:    resp,
	})
}

func (a *Agent) midRunGoal(ctx context.Context, opts *ProcessOptions, taskGoal string, transcript []*messages.Message) string {
	if opts != nil && opts.OnMidRunCompact != nil {
		if g := strings.TrimSpace(opts.OnMidRunCompact(ctx, transcript)); g != "" {
			return g
		}
	}
	return strings.TrimSpace(taskGoal)
}

func compactMessagesForSummary(history []*messages.Message, userMessage, goal, prevSummary string, injected []string, resp []*messages.Message) []*messages.Message {
	return memory.BuildTranscript(memory.TranscriptInput{
		Goal:        goal,
		PrevSummary: prevSummary,
		History:     history,
		UserMessage: userMessage,
		Injected:    injected,
		Response:    resp,
	})
}

// compactionShrinkSteps mirrors anomalyco/opencode's SHRINK_STEPS: each retry
// aims at a smaller share of the previous target instead of giving up when the
// compacted context is still large.
var compactionShrinkSteps = []float64{0.85, 0.70, 0.50, 0.35}

// compactMidRun calls the budget-aware compactor when the caller wired one.
func compactMidRun(ctx context.Context, opts *ProcessOptions, msgs []*messages.Message, budget int) ([]*messages.Message, error) {
	if opts == nil {
		return msgs, nil
	}
	if opts.CompactWithBudget != nil {
		return opts.CompactWithBudget(ctx, msgs, budget)
	}
	return opts.Compact(ctx, msgs)
}

// shrinkCompactedHistory reduces a compacted history that still cannot fit the
// budget. Levels escalate: keep the last exchange, keep the last user message,
// keep only the checkpoint + goal, then truncate the checkpoint/goal. This is
// PURU's equivalent of opencode's flattenAndDropOldest fallback: compaction
// never fails just because a large newest turn survived summarization.
func shrinkCompactedHistory(history []*messages.Message, goal string, level int) []*messages.Message {
	summary := memory.CheckpointSummary(history)
	base := memory.WithoutCheckpoint(history)
	var kept []*messages.Message
	switch {
	case level <= 0:
		kept = messages.KeepLastExchange(base)
	case level == 1:
		if u := lastUserMessage(base); u != nil {
			kept = []*messages.Message{u}
		}
	case level == 2:
		kept = nil
	default:
		if summary != "" {
			summary = truncateRunes(summary, 2000)
		}
		goal = truncateRunes(goal, 500)
	}
	out := messages.EnsureStartsWithUser(kept)
	out = memory.PrependCheckpoint(out, summary)
	return ensureGoalInHistory(out, goal)
}

func lastUserMessage(msgs []*messages.Message) *messages.Message {
	for i := len(msgs) - 1; i >= 0; i-- {
		if messages.IsUser(msgs[i]) && strings.TrimSpace(msgs[i].Text()) != "" {
			return msgs[i]
		}
	}
	return nil
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n...[truncated]"
}

// ProcessMessage runs one request: NO history trimming here — the caller
// (app layer) summarizes history with the model into a memory/context/*.md
// file when the token limit is hit, keeps a recent tail, and prepends a
// conversation checkpoint user message to history (OpenCode-style).
// Mid-run, if the loop exceeds the token limit, ProcessMessage can compact and
// restart the executor to continue the same task.
func (a *Agent) ProcessMessage(ctx context.Context, userMessage string, history []*messages.Message, opts *ProcessOptions) *ProcessResult {
	workspacePath := ""
	if a.Config != nil {
		workspacePath = a.Config.Workspace
	}
	if strings.TrimSpace(workspacePath) != "" {
		_ = workspace.Ensure(workspacePath)
	}

	chatKey := int64(0)
	if opts != nil {
		chatKey = opts.ChatID
	}
	BeginActiveAgentRun(chatKey)
	defer EndActiveAgentRun(chatKey)

	currentHistory := append([]*messages.Message(nil), history...)
	if a.Config != nil && strings.TrimSpace(a.Config.Workspace) != "" {
		currentHistory = memory.EnsureCheckpoint(currentHistory, memory.LatestSummaryForUser(a.Config.Workspace, chatKey))
	}
	originalInput := userMessage
	currentInput := userMessage
	profileSetup := ""
	if opts != nil && opts.InitProfile {
		profileSetup = prompt.ProfileSetupPrompt(workspacePath)
	}
	accumulatedResp := []*messages.Message{}
	accumulatedInjected := []string{}
	allResp := []*messages.Message{}
	allInjected := []string{}
	totalTokens := 0
	var lastUsage Usage
	lastFinishReason := ""

	persistHistory := func(history []*messages.Message, input string, injected []string, resp []*messages.Message) []*messages.Message {
		out := make([]*messages.Message, 0, len(history)+1+len(injected)+len(resp))
		out = append(out, history...)
		um := &messages.Message{Role: "user"}
		messages.SetContentString(um, input)
		out = append(out, um)
		for _, inj := range injected {
			im := &messages.Message{Role: "user"}
			messages.SetContentString(im, inj)
			out = append(out, im)
		}
		out = append(out, resp...)
		return out
	}

	const maxMidRunCompactions = 6
	shrinkAttempt := 0
	overflowRetries := 0
	// compactedOnce marks that a summary checkpoint already exists for this
	// turn, so consecutive provider-overflow rejections can shrink the
	// compacted history instead of paying for another summarization of the
	// same content. (The needsCompaction path always re-compacts: that
	// segment may have aborted precisely because the last compaction did
	// not shrink enough.)
	compactedOnce := false
	for attempt := 0; attempt <= maxMidRunCompactions; attempt++ {
		memoryContent := ""
		if a.Config != nil {
			if b, err := os.ReadFile(a.Config.MemoryPath()); err == nil {
				memoryContent = string(b)
			}
		}
		taskGoal := strings.TrimSpace(originalInput)
		if opts != nil && strings.TrimSpace(opts.TaskGoal) != "" {
			taskGoal = strings.TrimSpace(opts.TaskGoal)
		}

		toolMap, terr := a.toolsFor(opts)
		if terr != nil || len(toolMap) == 0 {
			log.Printf("[ai] ToolsBuild failed (err=%v, tools=%d)", terr, len(toolMap))
			return errResult()
		}
		protocol := a.toolProtocolFor(opts, toolMap)

		systemPrompt, err := prompt.Build(prompt.Request{
			Workspace:         workspacePath,
			Memory:            memoryContent,
			Channel:           processChannel(opts),
			ChatID:            processChatID(opts),
			SenderID:          processSenderID(opts),
			SenderDisplayName: processSenderName(opts),
			ToolProtocol:      protocol.SystemPrompt(),
			MCP:               a.MCPPromptCatalog(),
			Policy:            a.Config.SkillsPolicy(),
			Timezone:          a.Config.EffectiveTimezone(),
		})
		if err != nil {
			log.Printf("[ai] prompt.Build failed: %v", err)
			systemPrompt = ""
		}

		// Compaction target for the current model; the same value the
		// requestAgent trigger uses. The shrink loop below aims lower on
		// each retry instead of aborting on a before/after ratio.
		historyLimit := 0
		if a.Config != nil {
			modelName := ""
			if opts != nil {
				modelName = opts.Model
			}
			historyLimit = a.Config.EffectiveHistoryTokenBudgetFor(modelName)
		}

		runInput := currentInput
		if profileSetup != "" && currentInput == originalInput {
			runInput = profileSetup + "\n\n---\n\n" + currentInput
		}
		run, rerr := a.runOnce(ctx, systemPrompt, currentHistory, runInput, opts, toolMap, protocol)
		if rerr != nil {
			canCompact := opts != nil && (opts.Compact != nil || opts.CompactWithBudget != nil)
			if IsContextOverflowError(rerr) && canCompact && overflowRetries < len(compactionShrinkSteps) && attempt < maxMidRunCompactions {
				overflowRetries++
				log.Printf("[ai] context overflow, forcing compaction retry=%d: %v", overflowRetries, rerr)
				prevSummary := memory.CheckpointSummary(currentHistory)
				if prevSummary == "" && a.Config != nil {
					prevSummary = memory.LatestSummaryForUser(a.Config.Workspace, chatKey)
				}
				goalTranscript := a.midRunTranscript(currentHistory, originalInput, accumulatedInjected, accumulatedResp, prevSummary)
				taskGoal = a.midRunGoal(ctx, opts, taskGoal, goalTranscript)
				if compactedOnce {
					// The previous compaction's checkpoint is still current:
					// this run was rejected before producing new responses, so
					// re-summarizing would only repeat the same summary. Shrink
					// the compacted history one more level instead.
					currentHistory = shrinkCompactedHistory(currentHistory, taskGoal, overflowRetries-1)
					log.Printf("[ai] overflow compact #%d reusing checkpoint, shrink-only tokens=%d goal_len=%d", overflowRetries, tokens.CountConversation(currentHistory), len([]rune(taskGoal)))
					currentInput = midRunCompactionHint
					if taskGoal != "" {
						currentInput = midRunCompactionHint + "\n\nPINNED USER GOAL:\n" + taskGoal
					}
					accumulatedResp = nil
					accumulatedInjected = nil
					continue
				}
				if opts.OnCompacting != nil {
					opts.OnCompacting(true)
				}
				compactMsgs := compactMessagesForSummary(currentHistory, originalInput, taskGoal, prevSummary, accumulatedInjected, accumulatedResp)
				budget := 0
				if historyLimit > 0 {
					idx := overflowRetries
					if idx >= len(compactionShrinkSteps) {
						idx = len(compactionShrinkSteps) - 1
					}
					budget = int(float64(historyLimit) * compactionShrinkSteps[idx])
				}
				compacted, cerr := compactMidRun(ctx, opts, compactMsgs, budget)
				if opts.OnCompacting != nil {
					opts.OnCompacting(false)
				}
				if cerr != nil {
					log.Printf("[ai] overflow compaction failed: %v", cerr)
					return makeResult("Context too long and compaction failed. Please /clear or shorten the request.", allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
				}
				compactedOnce = true
				currentHistory = ensureGoalInHistory(compacted, taskGoal)
				if overflowRetries >= 2 || (historyLimit > 0 && tokens.CountConversation(currentHistory) >= historyLimit) {
					// Provider rejected the request, so aim lower on each
					// retry (opencode's SHRINK_STEPS): last exchange, last
					// user, checkpoint+goal, truncated checkpoint.
					currentHistory = shrinkCompactedHistory(currentHistory, taskGoal, overflowRetries-1)
				}
				log.Printf("[ai] overflow compact #%d tokens=%d budget=%d goal_len=%d", overflowRetries, tokens.CountConversation(currentHistory), budget, len([]rune(taskGoal)))
				currentInput = midRunCompactionHint
				if taskGoal != "" {
					currentInput = midRunCompactionHint + "\n\nPINNED USER GOAL:\n" + taskGoal
				}
				accumulatedResp = nil
				accumulatedInjected = nil
				continue
			}
			if IsContextOverflowError(rerr) {
				log.Printf("[ai] context overflow after compaction retries exhausted: %v", rerr)
				return makeResult("Context too long and compaction could not reduce it enough. Please /clear or shorten the request.", allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
			}
			log.Printf("[ai] run failed: %v", rerr)
			return errResult()
		}

		accumulatedResp = append(accumulatedResp, run.responseMessages...)
		accumulatedInjected = append(accumulatedInjected, run.injectedUserMessages...)
		allResp = append(allResp, run.responseMessages...)
		allInjected = append(allInjected, run.injectedUserMessages...)
		totalTokens += run.totalTokens
		lastUsage = run.lastStepUsage
		if strings.TrimSpace(run.lastFinishReason) != "" {
			lastFinishReason = run.lastFinishReason
		}

		if run.needsCompaction {
			canCompact := opts != nil && (opts.Compact != nil || opts.CompactWithBudget != nil)
			if !canCompact || attempt >= maxMidRunCompactions {
				log.Printf("[ai] mid-run compaction unavailable or exhausted (attempt=%d)", attempt)
				return makeResult("Token limit reached during execution and compaction could not continue.", allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
			}
			prevSummary := memory.CheckpointSummary(currentHistory)
			if prevSummary == "" && a.Config != nil {
				prevSummary = memory.LatestSummaryForUser(a.Config.Workspace, chatKey)
			}
			goalTranscript := a.midRunTranscript(currentHistory, originalInput, accumulatedInjected, accumulatedResp, prevSummary)
			taskGoal = a.midRunGoal(ctx, opts, taskGoal, goalTranscript)
			// Note: unlike the overflow path above, this segment may have
			// aborted before producing responses precisely because the
			// previous compaction did not shrink enough — so always run a
			// fresh compaction (with the shrink budget) here.
			if opts.OnCompacting != nil {
				opts.OnCompacting(true)
			}
			compactMsgs := compactMessagesForSummary(currentHistory, originalInput, taskGoal, prevSummary, accumulatedInjected, accumulatedResp)
			beforeTokens := tokens.CountConversation(compactMsgs)
			budget := 0
			if historyLimit > 0 && shrinkAttempt > 0 {
				idx := shrinkAttempt
				if idx >= len(compactionShrinkSteps) {
					idx = len(compactionShrinkSteps) - 1
				}
				budget = int(float64(historyLimit) * compactionShrinkSteps[idx])
			}
			log.Printf("[ai] mid-run compact #%d chat=%d msgs=%d tokens=%d budget=%d shrink=%d goal_len=%d prev_summary=%d", attempt+1, chatKey, len(compactMsgs), beforeTokens, budget, shrinkAttempt, len([]rune(taskGoal)), len([]rune(prevSummary)))
			compacted, cerr := compactMidRun(ctx, opts, compactMsgs, budget)
			if opts.OnCompacting != nil {
				opts.OnCompacting(false)
			}
			if cerr != nil {
				log.Printf("[ai] mid-run compact failed: %v", cerr)
				return makeResult("Token limit reached during execution and compaction failed.", allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
			}
			compactedOnce = true
			currentHistory = ensureGoalInHistory(compacted, taskGoal)
			afterTokens := tokens.CountConversation(currentHistory)
			// Parity with opencode: never abort on a size ratio. If the
			// compacted history still cannot fit, shrink it progressively
			// (last exchange -> last user -> checkpoint+goal -> truncated)
			// and pass a smaller target to the next compaction.
			if historyLimit > 0 && afterTokens >= historyLimit {
				currentHistory = shrinkCompactedHistory(currentHistory, taskGoal, shrinkAttempt)
				shrinkAttempt++
				shrunk := tokens.CountConversation(currentHistory)
				log.Printf("[ai] mid-run compact #%d still over budget: before=%d after=%d shrunk=%d level=%d limit=%d", attempt+1, beforeTokens, afterTokens, shrunk, shrinkAttempt, historyLimit)
				if shrunk >= historyLimit && shrinkAttempt >= len(compactionShrinkSteps) {
					log.Printf("[ai] mid-run compaction exhausted shrink steps: limit=%d shrunk=%d", historyLimit, shrunk)
					return makeResult("Token limit reached during execution and compaction could not reduce context enough. Please start a new /clear chat or shorten the request.", allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
				}
			} else {
				shrinkAttempt = 0
				log.Printf("[ai] mid-run compact #%d before=%d after=%d limit=%d", attempt+1, beforeTokens, afterTokens, historyLimit)
			}
			currentInput = midRunCompactionHint
			if taskGoal != "" {
				currentInput = midRunCompactionHint + "\n\nPINNED USER GOAL:\n" + taskGoal
			}
			accumulatedResp = nil
			accumulatedInjected = nil
			continue
		}

		if run.hitStepLimit {
			return makeResult(stepLimitHint, allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
		}
		if strings.TrimSpace(run.finalText) != "" {
			return makeResult(run.finalText, allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
		}
		log.Printf("[ai] empty final text (finish_reason=%q)", run.lastFinishReason)
		return errResult()
	}

	return makeResult("Token limit reached during execution and compaction could not continue.", allResp, totalTokens, lastUsage, lastFinishReason, allInjected, persistHistory(currentHistory, currentInput, accumulatedInjected, accumulatedResp))
}

func makeResult(text string, resp []*messages.Message, total int, usage Usage, finishReason string, injected []string, persist []*messages.Message) *ProcessResult {
	if strings.TrimSpace(text) == "" {
		text = "Sorry, I can't respond right now."
	}
	return &ProcessResult{Text: text, ResponseMessages: resp, TotalTokens: total, LastStepUsage: usage, LastFinishReason: finishReason, InjectedUserMessages: injected, PersistHistory: persist}
}

func errResult() *ProcessResult {
	return &ProcessResult{Text: "Sorry, I can't respond right now."}
}

// processChannel reports the origin channel for the runtime context block.
func processChannel(opts *ProcessOptions) string {
	if opts != nil && strings.TrimSpace(opts.Channel) != "" {
		return strings.TrimSpace(opts.Channel)
	}
	return ""
}

// processChatID renders the chat id for the runtime context block.
func processChatID(opts *ProcessOptions) string {
	if opts == nil || opts.ChatID == 0 {
		return ""
	}
	return strconv.FormatInt(opts.ChatID, 10)
}

// processSenderID reports the Telegram sender id ("" outside Telegram).
func processSenderID(opts *ProcessOptions) string {
	if opts == nil || opts.User == nil || opts.User.ID == 0 {
		return ""
	}
	return strconv.FormatInt(opts.User.ID, 10)
}

// processSenderName renders "First Last (@username)" like picoclaw sender lines.
func processSenderName(opts *ProcessOptions) string {
	if opts == nil || opts.User == nil {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSpace(opts.User.FirstName) + " " + strings.TrimSpace(opts.User.LastName))
	if strings.TrimSpace(opts.User.Username) != "" {
		if name != "" {
			name += " (@" + strings.TrimSpace(opts.User.Username) + ")"
		} else {
			name = "@" + strings.TrimSpace(opts.User.Username)
		}
	}
	return name
}
