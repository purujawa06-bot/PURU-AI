// Package markers extracts the "# START" / "# END" delimited markdown body
// returned by auxiliary model calls (compaction summaries, goal judge
// verdicts, workspace file rewrites, image analysis). Those calls use plain
// markdown instead of tool calls so any chat model works; content outside the
// markers is ignored.
package markers

import "strings"

const (
	// Start and End are the marker lines around the markdown body.
	Start = "# START"
	End   = "# END"
)

// Extract returns the markdown body between the first "# START" marker line
// and the next "# END" marker line. Markers are matched case-insensitively
// ("# START" / "#START" and "# END" / "#END" with optional whitespace).
// Surrounding preamble/postamble and a wrapping code fence are discarded. ok
// is false when either marker is missing or the end comes before the start.
func Extract(out string) (string, bool) {
	out = strings.ReplaceAll(out, "\r\n", "\n")
	out = strings.ReplaceAll(out, "\r", "\n")
	lines := strings.Split(out, "\n")
	start := -1
	for i, line := range lines {
		if isMarker(line, "START") {
			start = i
			break
		}
	}
	if start < 0 {
		return "", false
	}
	end := -1
	for i := start + 1; i < len(lines); i++ {
		if isMarker(lines[i], "END") {
			end = i
			break
		}
	}
	if end < 0 {
		return "", false
	}
	body := strings.Join(lines[start+1:end], "\n")
	return strings.TrimSpace(trimFence(body)), true
}

// isMarker reports whether line is a "# START"/"# END" marker heading.
func isMarker(line, word string) bool {
	t := strings.ToUpper(strings.TrimSpace(line))
	t = strings.Join(strings.Fields(t), " ")
	t = strings.TrimSpace(strings.TrimRight(t, "#:"))
	return t == "# "+word || t == "#"+word
}

// trimFence strips a wrapping markdown code fence around the whole body, if
// the model added one despite instructions.
func trimFence(body string) string {
	body = strings.TrimSpace(body)
	if !strings.HasPrefix(body, "```") {
		return body
	}
	i := strings.IndexByte(body, '\n')
	if i < 0 {
		return body
	}
	body = strings.TrimSpace(body[i+1:])
	if strings.HasSuffix(body, "```") {
		body = strings.TrimSpace(strings.TrimSuffix(body, "```"))
	}
	return body
}
