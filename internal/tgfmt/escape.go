package tgfmt

import (
	"strings"
	"unicode/utf8"
)

// Escape escapes text for Telegram HTML parse mode.
func Escape(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			if r == utf8.RuneError {
				b.WriteRune('\uFFFD')
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// EscapeAttr escapes text for use inside an HTML attribute value.
func EscapeAttr(s string) string {
	return Escape(s)
}

// Trunc truncates s to at most n runes, appending "…" if truncated.
// It is rune-safe and avoids breaking UTF-8.
func Trunc(s string, n int) string {
	if n <= 0 {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return string(runes[:n-1]) + "…"
}
