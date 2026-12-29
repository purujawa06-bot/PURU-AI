package ai

import (
	"context"
	"io"
	"net/http"
	"os"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/markers"
)

// maxReadImageBytes caps one read_image input (base64 adds about 33% on the wire).
const maxReadImageBytes = 10 << 20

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
			llms.TextContent{Text: prompt + "\n\nReply with ONLY your analysis in markdown between the marker lines \"# START\" and \"# END\" (each on its own line). Do not call tools and put no text outside the markers."},
			llms.BinaryContent{MIMEType: mime, Data: data},
		},
	}}, llms.WithStreamingFunc(noopStream))
	if err != nil {
		return nil, outputErr("read_image.model_failed", err)
	}
	raw := ""
	if resp != nil && len(resp.Choices) > 0 && resp.Choices[0] != nil {
		raw = resp.Choices[0].Content
	}
	analysis, ok := markers.Extract(raw)
	if !ok {
		return nil, outputErr("read_image.invalid_format")
	}
	if analysis == "" {
		return nil, outputErr("read_image.empty")
	}
	return map[string]any{"path": path, "mime_type": mime, "output": analysis}, nil
}
