package tgfmt

import (
	"html"
	"regexp"
	"strings"
)

var tagRe = regexp.MustCompile(`(?is)<[^>]+>`)

// ToPlain converts Telegram HTML-ish content to plain text for fallback.
// It decodes entities and strips tags; intended as a safe last resort.
func ToPlain(s string) string {
	if s == "" {
		return ""
	}
	// Normalize <br> to newlines before stripping tags.
	s = strings.ReplaceAll(s, "<br>", "\n")
	s = strings.ReplaceAll(s, "<br/>", "\n")
	s = strings.ReplaceAll(s, "<br />", "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	// Trim excessive blank lines.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}
