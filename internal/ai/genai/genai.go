package genai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/tmc/langchaingo/llms"
	"google.golang.org/genai"
)

// Options configures the Gemini/GenAI client.
type Options struct {
	APIKey  string
	Model   string
	BaseURL string
	HTTP    *http.Client
}

// Model implements llms.Model over the official Google GenAI SDK.
type Model struct {
	client *genai.Client
	model  string

	mu         sync.Mutex
	signatures map[string][]byte // toolCallID -> thought signature
}

type streamState struct {
	fn func(ctx context.Context, chunk []byte) error
	m  *Model

	mu        sync.Mutex
	text      strings.Builder
	toolCalls []llms.ToolCall
	seen      map[string]int
}

// New creates a Gemini API-backed model.
func New(ctx context.Context, opt Options) (*Model, error) {
	if strings.TrimSpace(opt.APIKey) == "" {
		return nil, fmt.Errorf("genai: api_key is required")
	}
	if strings.TrimSpace(opt.Model) == "" {
		return nil, fmt.Errorf("genai: model is required")
	}
	cfg := &genai.ClientConfig{
		APIKey:  strings.TrimSpace(opt.APIKey),
		Backend: genai.BackendGeminiAPI,
	}
	if opt.HTTP != nil {
		cfg.HTTPClient = opt.HTTP
	}
	if base := strings.TrimSpace(opt.BaseURL); base != "" {
		cfg.HTTPOptions.BaseURL = strings.TrimRight(base, "/")
	}
	client, err := genai.NewClient(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("genai: create client: %w", err)
	}
	return &Model{
		client:     client,
		model:      strings.TrimSpace(opt.Model),
		signatures: map[string][]byte{},
	}, nil
}

// Call implements llms.Model.
func (m *Model) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	resp, err := m.GenerateContent(ctx, []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeHuman, prompt),
	}, options...)
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", nil
	}
	return resp.Choices[0].Content, nil
}

// GenerateContent implements llms.Model.
func (m *Model) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	if m == nil || m.client == nil {
		return nil, fmt.Errorf("genai: client not configured")
	}
	opts := llms.CallOptions{}
	for _, o := range options {
		o(&opts)
	}

	system, contents, err := m.convertMessages(messages)
	if err != nil {
		return nil, err
	}
	cfg := m.buildConfig(opts, system)

	// Always stream (GenerateContentStream): the single request method for
	// chat, compaction, and goal/judge calls, mirroring the OpenAI-compatible
	// client. A nil StreamingFunc is fine: chunks are assembled internally.
	return m.generateStream(ctx, contents, cfg, opts.StreamingFunc)
}

func (m *Model) generateStream(ctx context.Context, contents []*genai.Content, cfg *genai.GenerateContentConfig, fn func(ctx context.Context, chunk []byte) error) (*llms.ContentResponse, error) {
	state := &streamState{fn: fn, m: m, seen: map[string]int{}}
	var last *genai.GenerateContentResponse
	for resp, err := range m.client.Models.GenerateContentStream(ctx, m.model, contents, cfg) {
		if err != nil {
			return nil, err
		}
		last = resp
		if err := state.consume(resp); err != nil {
			return nil, err
		}
	}
	if last == nil {
		return &llms.ContentResponse{Choices: []*llms.ContentChoice{{}}}, nil
	}
	out := state.response(last)
	m.rememberSignatures(out)
	return out, nil
}

func (m *Model) buildConfig(opts llms.CallOptions, system *genai.Content) *genai.GenerateContentConfig {
	cfg := &genai.GenerateContentConfig{}
	if system != nil {
		cfg.SystemInstruction = system
	}
	if opts.Temperature > 0 {
		t := float32(opts.Temperature)
		cfg.Temperature = &t
	}
	if opts.MaxTokens > 0 {
		cfg.MaxOutputTokens = int32(opts.MaxTokens)
	}
	if tools := convertCallTools(opts); len(tools) > 0 {
		cfg.Tools = tools
	}
	if tc := forcedToolConfig(opts.ToolChoice); tc != nil {
		cfg.ToolConfig = tc
	}
	return cfg
}

// forcedToolConfig translates a langchaingo ToolChoice (a specific
// llms.ToolChoice, or the strings "required"/"any"/"none") into a Gemini
// function-calling config that forces a tool call.
func forcedToolConfig(choice any) *genai.ToolConfig {
	var names []string
	switch c := choice.(type) {
	case llms.ToolChoice:
		if c.Function != nil && c.Function.Name != "" {
			names = []string{c.Function.Name}
		}
	case *llms.ToolChoice:
		if c != nil && c.Function != nil && c.Function.Name != "" {
			names = []string{c.Function.Name}
		}
	case string:
		switch c {
		case "none":
			return &genai.ToolConfig{FunctionCallingConfig: &genai.FunctionCallingConfig{Mode: genai.FunctionCallingConfigModeNone}}
		case "required", "any":
		default:
			return nil
		}
	default:
		return nil
	}
	return &genai.ToolConfig{FunctionCallingConfig: &genai.FunctionCallingConfig{
		Mode:                 genai.FunctionCallingConfigModeAny,
		AllowedFunctionNames: names,
	}}
}

func convertCallTools(opts llms.CallOptions) []*genai.Tool {
	decls := make([]*genai.FunctionDeclaration, 0, len(opts.Tools)+len(opts.Functions))
	seen := map[string]struct{}{}
	for _, t := range opts.Tools {
		if t.Function == nil || t.Function.Name == "" {
			continue
		}
		if _, ok := seen[t.Function.Name]; ok {
			continue
		}
		seen[t.Function.Name] = struct{}{}
		decls = append(decls, &genai.FunctionDeclaration{
			Name:                 t.Function.Name,
			Description:          t.Function.Description,
			ParametersJsonSchema: t.Function.Parameters,
		})
	}
	// Agent currently sends tool schemas via WithFunctions (deprecated in
	// langchaingo v0.1.14). Accept both so Gemini gets function declarations.
	for _, fn := range opts.Functions {
		if fn.Name == "" {
			continue
		}
		if _, ok := seen[fn.Name]; ok {
			continue
		}
		seen[fn.Name] = struct{}{}
		decls = append(decls, &genai.FunctionDeclaration{
			Name:                 fn.Name,
			Description:          fn.Description,
			ParametersJsonSchema: fn.Parameters,
		})
	}
	if len(decls) == 0 {
		return nil
	}
	return []*genai.Tool{{FunctionDeclarations: decls}}
}
func (m *Model) convertMessages(msgs []llms.MessageContent) (*genai.Content, []*genai.Content, error) {
	toolNameByID := map[string]string{}
	for _, msg := range msgs {
		for _, p := range msg.Parts {
			if tc, ok := p.(llms.ToolCall); ok {
				if tc.ID != "" {
					name := tc.FunctionCall.Name
					if name == "" && tc.FunctionCall != nil {
						name = tc.FunctionCall.Name
					}
					toolNameByID[tc.ID] = name
				}
			}
		}
	}

	var systemParts []string
	out := make([]*genai.Content, 0, len(msgs))
	for _, msg := range msgs {
		switch msg.Role {
		case llms.ChatMessageTypeSystem:
			if t := extractText(msg.Parts); t != "" {
				systemParts = append(systemParts, t)
			}
		case llms.ChatMessageTypeHuman, llms.ChatMessageTypeGeneric:
			c, err := convertUserContent(msg.Parts)
			if err != nil {
				return nil, nil, err
			}
			if c != nil {
				out = append(out, c)
			}
		case llms.ChatMessageTypeAI:
			c, err := m.convertAIContent(msg.Parts)
			if err != nil {
				return nil, nil, err
			}
			if c != nil {
				out = append(out, c)
			}
		case llms.ChatMessageTypeTool:
			c, err := m.convertToolContent(msg.Parts, toolNameByID)
			if err != nil {
				return nil, nil, err
			}
			if c != nil {
				out = append(out, c)
			}
		default:
			// Treat unknown roles as user text to avoid dropping context.
			if t := extractText(msg.Parts); t != "" {
				out = append(out, genai.NewContentFromText(t, genai.RoleUser))
			}
		}
	}

	var system *genai.Content
	if len(systemParts) > 0 {
		system = genai.NewContentFromText(strings.Join(systemParts, "\n\n"), genai.RoleUser)
	}
	return system, out, nil
}

func extractText(parts []llms.ContentPart) string {
	var b strings.Builder
	for _, p := range parts {
		switch v := p.(type) {
		case llms.TextContent:
			b.WriteString(v.Text)
		case llms.ToolCall:
			// ignore
		case llms.ToolCallResponse:
			if v.Content != "" {
				b.WriteString(v.Content)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func convertUserContent(parts []llms.ContentPart) (*genai.Content, error) {
	out := &genai.Content{Role: genai.RoleUser}
	for _, p := range parts {
		switch v := p.(type) {
		case llms.TextContent:
			if v.Text != "" {
				out.Parts = append(out.Parts, genai.NewPartFromText(v.Text))
			}
		case llms.ImageURLContent:
			part, err := imagePartFromURL(v.URL)
			if err != nil {
				// Fall back to text reference rather than failing the whole turn.
				out.Parts = append(out.Parts, genai.NewPartFromText("[image: "+v.URL+"]"))
				continue
			}
			out.Parts = append(out.Parts, part)
		case llms.BinaryContent:
			if len(v.Data) == 0 {
				continue
			}
			mt := v.MIMEType
			if mt == "" {
				mt = "application/octet-stream"
			}
			out.Parts = append(out.Parts, genai.NewPartFromBytes(v.Data, mt))
		case llms.ToolCallResponse:
			// Some callers may put tool responses in human content; handle gracefully.
			name := v.Name
			out.Parts = append(out.Parts, genai.NewPartFromFunctionResponse(name, map[string]any{"output": v.Content}))
		}
	}
	if len(out.Parts) == 0 {
		return nil, nil
	}
	return out, nil
}
func (m *Model) convertAIContent(parts []llms.ContentPart) (*genai.Content, error) {
	out := &genai.Content{Role: genai.RoleModel}
	for _, p := range parts {
		switch v := p.(type) {
		case llms.TextContent:
			if v.Text != "" {
				out.Parts = append(out.Parts, genai.NewPartFromText(v.Text))
			}
		case llms.ToolCall:
			fc := v.FunctionCall
			name := ""
			args := map[string]any{}
			if fc != nil {
				name = fc.Name
				args = parseArgs(fc.Arguments)
			}
			id := strings.TrimSpace(v.ID)
			if id == "" {
				id = name
			}
			part := genai.NewPartFromFunctionCall(name, args)
			if part.FunctionCall != nil {
				part.FunctionCall.ID = id
				if sig := m.signatureFor(id); len(sig) > 0 {
					part.ThoughtSignature = sig
				}
			}
			out.Parts = append(out.Parts, part)
		}
	}
	if len(out.Parts) == 0 {
		return nil, nil
	}
	m.ensureThoughtSignatures(out.Parts)
	return out, nil
}

func (m *Model) convertToolContent(parts []llms.ContentPart, toolNameByID map[string]string) (*genai.Content, error) {
	out := &genai.Content{Role: genai.RoleUser}
	for _, p := range parts {
		tr, ok := p.(llms.ToolCallResponse)
		if !ok {
			if t, ok := p.(llms.TextContent); ok && t.Text != "" {
				out.Parts = append(out.Parts, genai.NewPartFromText(t.Text))
			}
			continue
		}
		name := strings.TrimSpace(tr.Name)
		if name == "" {
			name = toolNameByID[tr.ToolCallID]
		}
		if name == "" {
			name = tr.ToolCallID
		}
		resp := toolResponseMap(tr.Content)
		part := genai.NewPartFromFunctionResponse(name, resp)
		if part.FunctionResponse != nil {
			part.FunctionResponse.ID = tr.ToolCallID
		}
		out.Parts = append(out.Parts, part)
	}
	if len(out.Parts) == 0 {
		return nil, nil
	}
	return out, nil
}

func toolResponseMap(content string) map[string]any {
	s := strings.TrimSpace(content)
	if s == "" {
		return map[string]any{"output": ""}
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(s), &obj); err == nil {
		return obj
	}
	return map[string]any{"output": content}
}

func parseArgs(s string) map[string]any {
	s = strings.TrimSpace(s)
	if s == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err == nil {
		return m
	}
	return map[string]any{"input": s}
}
func imagePartFromURL(u string) (*genai.Part, error) {
	if strings.HasPrefix(u, "data:") {
		// data:<mime>;base64,<data>
		comma := strings.Index(u, ",")
		if comma < 0 {
			return nil, fmt.Errorf("invalid data URL")
		}
		meta := u[5:comma]
		data := u[comma+1:]
		mime := "application/octet-stream"
		if semi := strings.Index(meta, ";"); semi >= 0 {
			if meta[:semi] != "" {
				mime = meta[:semi]
			}
		} else if meta != "" {
			mime = meta
		}
		dec, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			dec, err = base64.RawStdEncoding.DecodeString(data)
			if err != nil {
				return nil, err
			}
		}
		return genai.NewPartFromBytes(dec, mime), nil
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		// Gemini can fetch some URLs via FileData, but the safest generic path
		// is to pass as a URI part where supported. Fall back is handled by caller.
		return genai.NewPartFromURI(u, ""), nil
	}
	return nil, fmt.Errorf("unsupported image URL")
}

func (m *Model) signatureFor(id string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.signatures[id]
}

func (m *Model) rememberSignature(id string, sig []byte) {
	if id == "" || len(sig) == 0 {
		return
	}
	m.mu.Lock()
	m.signatures[id] = append([]byte(nil), sig...)
	m.mu.Unlock()
}

func (m *Model) rememberSignatures(resp *llms.ContentResponse) {
	// Thought signatures are cached when converting responses/parts; langchaingo
	// v0.1.14 ToolCall has no ThoughtSignature field.
	_ = resp
}

func (m *Model) ensureThoughtSignatures(parts []*genai.Part) {
	// Gemini 3 requires thought signatures on function call parts in the current
	// turn. If we don't have one (e.g. after restart), use the documented skip
	// validator sentinel to avoid a hard 400.
	var firstFC *genai.Part
	for _, p := range parts {
		if p != nil && p.FunctionCall != nil {
			firstFC = p
			break
		}
	}
	for _, p := range parts {
		if p == nil || p.FunctionCall == nil {
			continue
		}
		if len(p.ThoughtSignature) > 0 {
			continue
		}
		if p == firstFC {
			p.ThoughtSignature = []byte("skip_thought_signature_validator")
		}
	}
}
func (m *Model) convertResponse(resp *genai.GenerateContentResponse) (*llms.ContentResponse, error) {
	if resp == nil {
		return &llms.ContentResponse{Choices: []*llms.ContentChoice{{}}}, nil
	}
	out := &llms.ContentResponse{}

	if len(resp.Candidates) == 0 {
		out.Choices = []*llms.ContentChoice{{GenerationInfo: generationInfo(resp)}}
		return out, nil
	}

	choices := make([]*llms.ContentChoice, 0, len(resp.Candidates))
	for _, cand := range resp.Candidates {
		choice := &llms.ContentChoice{
			StopReason:     string(cand.FinishReason),
			GenerationInfo: generationInfo(resp),
		}
		if cand == nil || cand.Content == nil {
			choices = append(choices, choice)
			continue
		}
		var text strings.Builder
		var reasoning strings.Builder
		for _, part := range cand.Content.Parts {
			if part == nil {
				continue
			}
			if part.FunctionCall != nil {
				tc := toolCallFromPart(part)
				choice.ToolCalls = append(choice.ToolCalls, tc)
				continue
			}
			if part.Text != "" {
				if part.Thought {
					reasoning.WriteString(part.Text)
				} else {
					text.WriteString(part.Text)
				}
			}
		}
		choice.Content = text.String()
		if reasoning.Len() > 0 {
			choice.ReasoningContent = reasoning.String()
		}
		choices = append(choices, choice)
	}
	out.Choices = choices
	return out, nil
}

func generationInfo(resp *genai.GenerateContentResponse) map[string]any {
	info := map[string]any{}
	if resp == nil {
		return info
	}
	if resp.UsageMetadata != nil {
		info["PromptTokens"] = int(resp.UsageMetadata.PromptTokenCount)
		info["CompletionTokens"] = int(resp.UsageMetadata.CandidatesTokenCount)
		info["TotalTokens"] = int(resp.UsageMetadata.TotalTokenCount)
	}
	return info
}

func toolCallFromPart(part *genai.Part) llms.ToolCall {
	fc := part.FunctionCall
	id := strings.TrimSpace(fc.ID)
	if id == "" {
		id = strings.TrimSpace(fc.Name)
	}
	args, _ := json.Marshal(fc.Args)
	return llms.ToolCall{
		ID:           id,
		Type:         "function",
		FunctionCall: &llms.FunctionCall{Name: fc.Name, Arguments: string(args)},
	}
}

func (s *streamState) consume(resp *genai.GenerateContentResponse) error {
	if resp == nil || len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil {
		return nil
	}
	for _, part := range resp.Candidates[0].Content.Parts {
		if part == nil {
			continue
		}
		if part.Text != "" && !part.Thought {
			s.mu.Lock()
			s.text.WriteString(part.Text)
			s.mu.Unlock()
			if s.fn != nil {
				if err := s.fn(context.Background(), []byte(part.Text)); err != nil {
					return err
				}
			}
		}
		if part.FunctionCall != nil {
			tc := toolCallFromPart(part)
			s.mu.Lock()
			if idx, ok := s.seen[tc.ID]; ok {
				s.toolCalls[idx] = tc
			} else {
				s.seen[tc.ID] = len(s.toolCalls)
				s.toolCalls = append(s.toolCalls, tc)
			}
			s.mu.Unlock()
		}
	}
	return nil
}

func (s *streamState) response(last *genai.GenerateContentResponse) *llms.ContentResponse {
	out := &llms.ContentResponse{}
	choice := &llms.ContentChoice{GenerationInfo: generationInfo(last)}
	if last != nil && len(last.Candidates) > 0 && last.Candidates[0] != nil {
		choice.StopReason = string(last.Candidates[0].FinishReason)
	}
	s.mu.Lock()
	choice.Content = s.text.String()
	choice.ToolCalls = append([]llms.ToolCall(nil), s.toolCalls...)
	s.mu.Unlock()
	out.Choices = []*llms.ContentChoice{choice}
	return out
}
