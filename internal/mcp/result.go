package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxResultChars = 20000

func flattenResult(res *sdk.CallToolResult) (string, error) {
	if res == nil {
		return "", nil
	}
	var parts []string
	for _, c := range res.Content {
		switch v := c.(type) {
		case *sdk.TextContent:
			if strings.TrimSpace(v.Text) != "" {
				parts = append(parts, v.Text)
			}
		default:
			b, err := json.Marshal(v)
			if err == nil {
				parts = append(parts, string(b))
			} else {
				parts = append(parts, fmt.Sprintf("%T", v))
			}
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		b, err := json.Marshal(res.StructuredContent)
		if err == nil {
			parts = append(parts, string(b))
		}
	}
	out := strings.TrimSpace(strings.Join(parts, "\n"))
	out = truncate(out, maxResultChars)
	if res.IsError {
		if out == "" {
			out = "mcp tool returned an error"
		}
		return out, fmt.Errorf("%s", out)
	}
	return out, nil
}

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + fmt.Sprintf("\n...[truncated %d chars]", len(s)-max)
}
