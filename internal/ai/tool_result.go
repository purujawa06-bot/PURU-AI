package ai

import (
	"encoding/json"
	"fmt"
)

// okResult builds a successful structured tool result. Extra fields are merged
// into {"ok":true,"tool":name,...}. If fields contain "ok" or "tool", they are
// overwritten to keep the envelope consistent.
func okResult(name string, fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields)+2)
	for k, v := range fields {
		out[k] = v
	}
	out["ok"] = true
	out["tool"] = name
	return out
}

// errorResult builds a failed structured tool result.
func errorResult(name string, err error) map[string]any {
	msg := "unknown error"
	if err != nil {
		msg = err.Error()
	}
	return map[string]any{"ok": false, "tool": name, "error": msg}
}

// normalizeToolOutput guarantees every tool output reaching the model is a JSON
// object with "ok" and "tool". Structured maps get the envelope merged in;
// scalars/arrays/strings are wrapped under "output".
func normalizeToolOutput(name string, val any) any {
	if val == nil {
		return okResult(name, map[string]any{"output": nil})
	}
	if m, ok := val.(map[string]any); ok {
		return normalizeMapResult(name, m)
	}
	// Round-trip through JSON so structs (execResult, etc.) become objects.
	b, err := json.Marshal(val)
	if err != nil {
		return errorResult(name, fmt.Errorf("marshal tool output: %w", err))
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err == nil {
		return normalizeMapResult(name, m)
	}
	var generic any
	if err := json.Unmarshal(b, &generic); err != nil {
		return errorResult(name, fmt.Errorf("decode tool output: %w", err))
	}
	return okResult(name, map[string]any{"output": generic})
}

func normalizeMapResult(name string, m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+2)
	for k, v := range m {
		out[k] = v
	}
	if _, hasOK := out["ok"]; !hasOK {
		// Backward compat: legacy {"error":...} without ok means failure.
		if errVal, hasErr := out["error"]; hasErr && errVal != nil && fmt.Sprint(errVal) != "" {
			out["ok"] = false
		} else if success, hasSuccess := out["success"]; hasSuccess {
			if b, ok := success.(bool); ok {
				out["ok"] = b
			} else {
				out["ok"] = true
			}
		} else {
			out["ok"] = true
		}
	}
	if _, hasTool := out["tool"]; !hasTool {
		out["tool"] = name
	}
	return out
}
