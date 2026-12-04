package tgfmt

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const DefaultLimit = 3900

// UTF16Len returns the length of s in UTF-16 code units, as Telegram counts them.
func UTF16Len(s string) int {
	// Fast path for ASCII
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return len(s)
	}
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Split splits HTML into chunks of at most limit UTF-16 code units.
// It prefers splitting at paragraph/line/sentence/space boundaries and
// reopens/closes common Telegram HTML tags across boundaries.
func Split(html string, limit int) []string {
	if limit <= 0 {
		limit = DefaultLimit
	}
	html = strings.TrimSpace(html)
	if html == "" {
		return []string{""}
	}
	if UTF16Len(html) <= limit {
		return []string{html}
	}

	var parts []string
	remaining := html
	for UTF16Len(remaining) > limit {
		cut := findCut(remaining, limit)
		if cut <= 0 {
			cut = forceCut(remaining, limit)
		}
		chunk := strings.TrimSpace(remaining[:cut])
		rest := strings.TrimSpace(remaining[cut:])

		// Balance tags in chunk; reopen in rest
		openTags := openTagStack(chunk)
		closeSuffix := closeTags(openTags)
		openPrefix := openTagsPrefix(openTags)

		chunk = strings.TrimSpace(chunk + closeSuffix)
		// Ensure chunk is within limit
		for UTF16Len(chunk) > limit && cut > 0 {
			cut = prevCut(remaining, cut)
			if cut <= 0 {
				cut = forceCut(strings.TrimSpace(remaining), limit)
				chunk = strings.TrimSpace(remaining[:cut])
				rest = strings.TrimSpace(remaining[cut:])
				openTags = openTagStack(chunk)
				closeSuffix = closeTags(openTags)
				openPrefix = openTagsPrefix(openTags)
				chunk = strings.TrimSpace(chunk + closeSuffix)
				break
			}
			chunk = strings.TrimSpace(remaining[:cut])
			rest = strings.TrimSpace(remaining[cut:])
			openTags = openTagStack(chunk)
			closeSuffix = closeTags(openTags)
			openPrefix = openTagsPrefix(openTags)
			chunk = strings.TrimSpace(chunk + closeSuffix)
		}
		if !tagsBalanced(chunk) {
			chunk = Escape(ToPlain(chunk))
		}
		if strings.TrimSpace(chunk) != "" {
			parts = append(parts, chunk)
		}
		remaining = openPrefix + rest
		if !tagsBalanced(remaining) {
			remaining = Escape(ToPlain(remaining))
		}
		if strings.TrimSpace(remaining) == "" {
			break
		}
		// Safety: avoid infinite loop
		if len(parts) > 20 {
			break
		}
	}
	remaining = strings.TrimSpace(remaining)
	if remaining != "" {
		if UTF16Len(remaining) > limit {
			// Hard split remaining as plain text
			for _, p := range hardSplitPlain(ToPlain(remaining), limit) {
				if strings.TrimSpace(p) != "" {
					parts = append(parts, Escape(p))
				}
			}
		} else {
			if !tagsBalanced(remaining) {
				remaining = Escape(ToPlain(remaining))
			}
			parts = append(parts, remaining)
		}
	}
	if len(parts) == 0 {
		return []string{""}
	}
	return parts
}

type tagToken struct {
	name string
	raw  string // full opening tag like <pre><code class="language-go">
}

func openTagStack(s string) []tagToken {
	var stack []tagToken
	i := 0
	for i < len(s) {
		if s[i] != '<' {
			i++
			continue
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			break
		}
		raw := s[i : i+j+1]
		tag := s[i+1 : i+j]
		i += j + 1
		if tag == "" || strings.HasPrefix(tag, "!") {
			continue
		}
		closing := strings.HasPrefix(tag, "/")
		if closing {
			tag = tag[1:]
		}
		name := tagName(tag)
		if name == "" {
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(tag), "/") {
			continue
		}
		if !closing {
			stack = append(stack, tagToken{name: name, raw: raw})
		} else {
			for k := len(stack) - 1; k >= 0; k-- {
				if stack[k].name == name {
					stack = stack[:k]
					break
				}
			}
		}
	}
	return stack
}

func tagName(tag string) string {
	name := tag
	for k, r := range tag {
		if r == ' ' || r == '\t' || r == '\n' || r == '/' {
			name = tag[:k]
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(name))
}

func closeTags(stack []tagToken) string {
	if len(stack) == 0 {
		return ""
	}
	var b strings.Builder
	for i := len(stack) - 1; i >= 0; i-- {
		b.WriteString("</")
		b.WriteString(stack[i].name)
		b.WriteString(">")
	}
	return b.String()
}

func openTagsPrefix(stack []tagToken) string {
	if len(stack) == 0 {
		return ""
	}
	var b strings.Builder
	for _, t := range stack {
		b.WriteString(t.raw)
	}
	return b.String()
}

func findCut(s string, limit int) int {
	// limit is UTF-16 units for the chunk including potential close tags overhead.
	// Reserve overhead for closing tags (roughly 80 units is enough for our subset).
	target := limit - 80
	if target < limit/2 {
		target = limit - 20
	}
	if target < 100 {
		target = limit
	}
	byteIdx := byteIndexForUTF16(s, target)
	if byteIdx <= 0 {
		byteIdx = forceCut(s, target)
	}
	if byteIdx > len(s) {
		byteIdx = len(s)
	}
	// Try preferred boundaries back from byteIdx
	candidates := []string{"\n\n", "\n", ". ", "! ", "? ", " "}
	best := -1
	for _, sep := range candidates {
		pos := strings.LastIndex(s[:byteIdx], sep)
		if pos > 0 {
			cut := pos + len(sep)
			// Don't cut too early
			if UTF16Len(s[:cut]) >= target/2 {
				best = cut
				break
			}
		}
	}
	if best > 0 {
		// Avoid cutting inside an HTML tag
		if insideTag(s, best) {
			best = adjustOutOfTag(s, best)
		}
		return best
	}
	cut := byteIdx
	if insideTag(s, cut) {
		cut = adjustOutOfTag(s, cut)
	}
	return cut
}

func prevCut(s string, cut int) int {
	// step back to previous line/space
	if cut <= 0 {
		return 0
	}
	window := s[:cut]
	for _, sep := range []string{"\n\n", "\n", " "} {
		pos := strings.LastIndex(window[:max(0, len(window)-1)], sep)
		if pos > 0 && UTF16Len(s[:pos+len(sep)]) > 100 {
			c := pos + len(sep)
			if insideTag(s, c) {
				c = adjustOutOfTag(s, c)
			}
			return c
		}
	}
	// force smaller
	return byteIndexForUTF16(s, max(100, UTF16Len(s[:cut])-100))
}

func insideTag(s string, idx int) bool {
	lastOpen := strings.LastIndexByte(s[:idx], '<')
	lastClose := strings.LastIndexByte(s[:idx], '>')
	return lastOpen > lastClose
}

func adjustOutOfTag(s string, idx int) int {
	// move to after next '>' or before previous '<'
	nextClose := strings.IndexByte(s[idx:], '>')
	if nextClose >= 0 {
		c := idx + nextClose + 1
		if c < len(s) {
			return c
		}
	}
	prevOpen := strings.LastIndexByte(s[:idx], '<')
	if prevOpen > 0 {
		return prevOpen
	}
	return idx
}

func byteIndexForUTF16(s string, limit int) int {
	if limit <= 0 {
		return 0
	}
	units := 0
	for i, r := range s {
		u := utf16.RuneLen(r)
		if units+u > limit {
			return i
		}
		units += u
	}
	return len(s)
}

func forceCut(s string, limit int) int {
	idx := byteIndexForUTF16(s, limit)
	if idx <= 0 {
		// at least advance one rune
		_, sz := utf8.DecodeRuneInString(s)
		if sz <= 0 {
			return 1
		}
		return sz
	}
	if insideTag(s, idx) {
		idx = adjustOutOfTag(s, idx)
	}
	return idx
}

func hardSplitPlain(s string, limit int) []string {
	var parts []string
	for UTF16Len(s) > limit {
		cut := byteIndexForUTF16(s, limit)
		if cut <= 0 {
			_, sz := utf8.DecodeRuneInString(s)
			if sz <= 0 {
				sz = 1
			}
			cut = sz
		}
		parts = append(parts, s[:cut])
		s = s[cut:]
	}
	if s != "" {
		parts = append(parts, s)
	}
	return parts
}
