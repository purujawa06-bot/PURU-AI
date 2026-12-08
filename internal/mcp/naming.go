package mcp

import (
	"crypto/sha1"
	"encoding/hex"
	"regexp"
	"strings"
)

var nonIdent = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

const maxToolName = 64

func sanitizeIdent(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "-", "_")
	s = nonIdent.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	if s == "" {
		s = "x"
	}
	return strings.ToLower(s)
}

// ExposedToolName builds a stable, model-safe tool name.
func ExposedToolName(server, tool string) string {
	ss := sanitizeIdent(server)
	ts := sanitizeIdent(tool)
	name := "mcp__" + ss + "__" + ts
	if len(name) <= maxToolName {
		return name
	}
	h := sha1.Sum([]byte(server + "\x00" + tool))
	suffix := hex.EncodeToString(h[:4])
	// keep prefix readable
	base := "mcp__" + ss + "__" + ts
	if len(base) > maxToolName-len(suffix)-1 {
		base = base[:maxToolName-len(suffix)-1]
	}
	base = strings.TrimRight(base, "_")
	return base + "_" + suffix
}
