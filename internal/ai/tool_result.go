package ai

import (
	"encoding/json"
	"strings"
)

const (
	HandledToolLLMNote   = "The requested output has already been delivered to the user in the current chat. Do not call send_file or any other delivery tool again. If you reply, provide only a brief confirmation."
	ArtifactPathsLLMNote = "Use `send_file` with one of these paths to send it to the user, or use file/exec tools to save it inside the workspace if requested."
)

// ToolResult represents the structured return value from tool execution.
// Ported from picoclaw pkg/tools/shared/result.go.
type ToolResult struct {
	ForLLM          string   `json:"for_llm"`
	ForUser         string   `json:"for_user,omitempty"`
	Silent          bool     `json:"silent"`
	IsError         bool     `json:"is_error"`
	Async           bool     `json:"async"`
	Err             error    `json:"-"`
	Media           []string `json:"media,omitempty"`
	ArtifactTags    []string `json:"artifact_tags,omitempty"`
	ResponseHandled bool     `json:"response_handled,omitempty"`
}

func (tr *ToolResult) ContentForLLM() string {
	if tr == nil {
		return ""
	}
	content := tr.ForLLM
	if content == "" && tr.Err != nil {
		content = tr.Err.Error()
	}
	if tr.ResponseHandled {
		if content == "" {
			return HandledToolLLMNote
		}
		if !strings.Contains(content, HandledToolLLMNote) {
			content += "\n" + HandledToolLLMNote
		}
	}
	if len(tr.ArtifactTags) > 0 {
		artifactNote := "Local artifact paths: " + strings.Join(tr.ArtifactTags, " ") + "\n" + ArtifactPathsLLMNote
		if content == "" {
			content = artifactNote
		} else if !strings.Contains(content, artifactNote) {
			content += "\n" + artifactNote
		}
	}
	if content != "" {
		return content
	}
	return ""
}

func NewToolResult(forLLM string) *ToolResult { return &ToolResult{ForLLM: forLLM} }
func SilentResult(forLLM string) *ToolResult  { return &ToolResult{ForLLM: forLLM, Silent: true} }
func AsyncResult(forLLM string) *ToolResult   { return &ToolResult{ForLLM: forLLM, Async: true} }
func ErrorResult(message string) *ToolResult  { return &ToolResult{ForLLM: message, IsError: true} }
func UserResult(content string) *ToolResult   { return &ToolResult{ForLLM: content, ForUser: content} }
func MediaResult(forLLM string, mediaRefs []string) *ToolResult {
	return &ToolResult{ForLLM: forLLM, Media: mediaRefs}
}

func (tr *ToolResult) MarshalJSON() ([]byte, error) {
	type Alias ToolResult
	return json.Marshal(&struct{ *Alias }{Alias: (*Alias)(tr)})
}

func (tr *ToolResult) WithError(err error) *ToolResult  { tr.Err = err; return tr }
func (tr *ToolResult) WithResponseHandled() *ToolResult { tr.ResponseHandled = true; return tr }
