package ai

import (
	"context"
	"fmt"
	"sort"
	"strings"

	ptp "github.com/purujawa06-bot/PuruToolsParser"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

// toolProtocol wraps a PuruToolsParser engine for text-based tool calling
// (puru/morph). Native method returns nil protocol.
type toolProtocol struct {
	method config.ToolsMethod
	engine *ptp.Engine
	tools  []ptp.Tool
}

func newToolProtocol(method config.ToolsMethod, toolMap map[string]*Tool) *toolProtocol {
	method = config.NormalizeToolsMethod(string(method))
	if method == config.ToolsNative {
		return nil
	}
	tools := make([]ptp.Tool, 0, len(toolMap))
	names := make([]string, 0, len(toolMap))
	for name := range toolMap {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t := toolMap[name]
		schema := sanitizeParams(t.Parameters)
		// PuruToolsParser expects a JSON Schema object; sanitizeParams already
		// normalizes type/properties.
		tools = append(tools, ptp.Tool{
			Name:        t.Name,
			Description: t.Description,
			Schema:      schema,
		})
	}
	var parser ptp.Parser
	switch method {
	case config.ToolsMorph:
		parser = ptp.NewMorphXML()
	default:
		parser = ptp.NewPuru()
	}
	eng := ptp.NewEngine(tools, parser)
	return &toolProtocol{method: method, engine: eng, tools: tools}
}

func (p *toolProtocol) Name() string {
	if p == nil {
		return string(config.ToolsNative)
	}
	return string(p.method)
}

// SystemPrompt returns protocol instructions to append to the system prompt.
func (p *toolProtocol) SystemPrompt() string {
	if p == nil || p.engine == nil {
		return ""
	}
	s := strings.TrimSpace(p.engine.SystemPrompt())
	if p.method == config.ToolsMorph {
		// MorphXML parser has no FormatResult; give the model an explicit result format.
		s += "\n\nAfter a tool is executed, the system will send the result as:\n<tool_result name=\"tool_name\" id=\"call_id\" status=\"ok|error\">\n...result...\n</tool_result>\nWait for that result before continuing."
	}
	return s
}

// Parse parses model text for tool calls.
func (p *toolProtocol) Parse(text string) *ptp.Result {
	if p == nil || p.engine == nil {
		return &ptp.Result{Segments: []ptp.Segment{{Kind: ptp.SegmentText, Text: text}}}
	}
	return p.engine.Parse(text)
}

// ParseWithRetry parses text; on failure asks gen for corrected output.
func (p *toolProtocol) ParseWithRetry(ctx context.Context, text string, gen ptp.Generator) (*ptp.Outcome, error) {
	if p == nil || p.engine == nil {
		r := &ptp.Result{Segments: []ptp.Segment{{Kind: ptp.SegmentText, Text: text}}}
		return &ptp.Outcome{Result: r, Attempts: 1}, nil
	}
	return p.engine.ParseWithRetry(ctx, text, gen)
}

// FormatToolCall renders a tool call in the active protocol (for history replay).
func (p *toolProtocol) FormatToolCall(name string, input map[string]any) string {
	if p == nil || p.engine == nil {
		return ""
	}
	return p.engine.FormatToolCall(name, input)
}

// FormatResult renders a tool result for the active protocol.
func (p *toolProtocol) FormatResult(callID, name, content string, isError bool) string {
	if p == nil {
		return content
	}
	if p.method == config.ToolsPuru {
		if pr, ok := p.engine.Parsers[0].(*ptp.Puru); ok {
			return pr.FormatResult(callID, name, content, isError)
		}
		// fallback
		pr := ptp.NewPuru()
		return pr.FormatResult(callID, name, content, isError)
	}
	status := "ok"
	if isError {
		status = "error"
	}
	if strings.TrimSpace(callID) == "" {
		callID = "call_0"
	}
	return fmt.Sprintf("<tool_result name=%q id=%q status=%q>\n%s\n</tool_result>", name, callID, status, content)
}

// HasCalls reports whether the result contains at least one accepted call.
func (p *toolProtocol) HasCalls(r *ptp.Result) bool {
	return r != nil && len(r.Calls) > 0 && !r.HasErrors()
}
