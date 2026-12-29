package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/tmc/langchaingo/llms"
)

// maxReadImageBytes caps one read_image input (base64 adds about 33% on the wire).
const maxReadImageBytes = 10 << 20

// imageAnalysisToolName is the function the vision model must call with its
// analysis (required by the prompt).
const imageAnalysisToolName = "submit_image_analysis"

func imageAnalysisTool() llms.Tool {
	return llms.Tool{Type: "function", Function: &llms.FunctionDefinition{
		Name:        imageAnalysisToolName,
		Description: "Submit your analysis of the image. You MUST call this exactly once; do not answer with plain text.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"analysis": map[string]any{"type": "string", "description": "Your analysis/answer about the image"},
			},
			"required": []string{"analysis"},
		},
	}}
}

// readImage sends a local image plus prompt to the request's model and returns
// its text answer. A provider rejection (e.g. a model without image support)
// is returned as the tool error.
func readImage(ctx context.Context, model llms.Model, workspace string, restrict bool, path, prompt string) (map[string]any, error) {
	if prompt == "" {
		return nil, outputErr("read_image.prompt_required")
	}
	abs, err := resolvePath(workspace, restrict, path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, outputErr("read_image.open_failed", err)
	}
	if !st.Mode().IsRegular() {
		return nil, outputErr("read_image.not_file", path)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, outputErr("read_image.open_failed", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxReadImageBytes+1))
	if err != nil {
		return nil, outputErr("read_image.open_failed", err)
	}
	if len(data) > maxReadImageBytes {
		return nil, outputErr("read_image.too_large", formatSize(maxReadImageBytes))
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return nil, outputErr("read_image.unsupported_format", mime)
	}
	if model == nil {
		return nil, errNoModel
	}
	// Skip retryModel: an "images not supported" rejection is permanent, so
	// retrying it 10 times would only stall the agent.
	if r, ok := model.(*retryModel); ok {
		model = r.inner
	}
	resp, err := model.GenerateContent(ctx, []llms.MessageContent{{
		Role: llms.ChatMessageTypeHuman,
		Parts: []llms.ContentPart{
			llms.TextContent{Text: prompt + "\n\nYou MUST respond by calling the submit_image_analysis function tool exactly once with your analysis. Do not answer with plain text."},
			llms.BinaryContent{MIMEType: mime, Data: data},
		},
	}}, llms.WithStreamingFunc(noopStream),
		llms.WithTools([]llms.Tool{imageAnalysisTool()}),
	)
	if err != nil {
		return nil, outputErr("read_image.model_failed", err)
	}
	analysis := ""
	if resp != nil {
		for _, ch := range resp.Choices {
			if ch == nil {
				continue
			}
			for _, tc := range ch.ToolCalls {
				if tc.FunctionCall != nil && strings.EqualFold(strings.TrimSpace(tc.FunctionCall.Name), imageAnalysisToolName) {
					var parsed struct {
						Analysis string `json:"analysis"`
					}
					if json.Unmarshal([]byte(strings.TrimSpace(tc.FunctionCall.Arguments)), &parsed) == nil {
						analysis = strings.TrimSpace(parsed.Analysis)
					}
				}
			}
		}
	}
	if analysis == "" {
		return nil, outputErr("read_image.empty")
	}
	return map[string]any{"path": path, "mime_type": mime, "output": analysis}, nil
}
