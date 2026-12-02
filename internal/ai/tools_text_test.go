package ai

import (
	"context"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

func testToolMap() map[string]*Tool {
	return map[string]*Tool{
		"write_file": {
			Name:        "write_file",
			Description: "write",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string"},
					"content": map[string]any{"type": "string"},
				},
				"required": []string{"path", "content"},
			},
			Run: func(ctx context.Context, args map[string]any) (any, error) { return "ok", nil },
		},
	}
}

func TestToolProtocolPuruParse(t *testing.T) {
	p := newToolProtocol(config.ToolsPuru, testToolMap())
	if p == nil {
		t.Fatal("nil protocol")
	}
	r := p.Parse("<puru_call name=\"write_file\">\n<puru_arg name=\"path\">a.txt</puru_arg>\n<puru_arg name=\"content\">hello</puru_arg>\n</puru_call>")
	if r == nil || len(r.Calls) != 1 {
		t.Fatalf("calls=%+v", r)
	}
	if r.Calls[0].Name != "write_file" {
		t.Fatalf("name=%s", r.Calls[0].Name)
	}
	if r.Calls[0].Input["path"] != "a.txt" {
		t.Fatalf("input=%+v", r.Calls[0].Input)
	}
}

func TestToolProtocolMorphParse(t *testing.T) {
	p := newToolProtocol(config.ToolsMorph, testToolMap())
	r := p.Parse("<write_file>\n<path>a.txt</path>\n<content>hello</content>\n</write_file>")
	if r == nil || len(r.Calls) != 1 {
		t.Fatalf("calls=%+v issues=%+v", r.Calls, r.Issues)
	}
	if r.Calls[0].Name != "write_file" {
		t.Fatalf("name=%s", r.Calls[0].Name)
	}
}

func TestToolProtocolFormatResult(t *testing.T) {
	p := newToolProtocol(config.ToolsPuru, testToolMap())
	s := p.FormatResult("call_1", "write_file", "ok", false)
	if s == "" || !containsAll(s, "puru_result", "call_1", "write_file") {
		t.Fatalf("got %q", s)
	}
	m := newToolProtocol(config.ToolsMorph, testToolMap())
	s2 := m.FormatResult("call_2", "write_file", "ok", false)
	if !containsAll(s2, "tool_result", "call_2", "write_file") {
		t.Fatalf("got %q", s2)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !stringsContains(s, sub) {
			return false
		}
	}
	return true
}

func stringsContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexString(s, sub) >= 0)
}
func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
