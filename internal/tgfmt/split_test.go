package tgfmt

import (
	"strings"
	"testing"
)

func TestUTF16Len(t *testing.T) {
	if got := UTF16Len("abc"); got != 3 {
		t.Fatalf("ascii: %d", got)
	}
	// 😀 is U+1F600, surrogate pair in UTF-16 => 2 units
	if got := UTF16Len("😀"); got != 2 {
		t.Fatalf("emoji: %d", got)
	}
}

func TestSplit_Short(t *testing.T) {
	parts := Split("<b>hi</b>", 100)
	if len(parts) != 1 || parts[0] != "<b>hi</b>" {
		t.Fatalf("unexpected: %#v", parts)
	}
}

func TestSplit_LongText(t *testing.T) {
	long := strings.Repeat("hello world ", 1000) // ~12000 chars
	parts := Split(Escape(long), 3900)
	if len(parts) < 2 {
		t.Fatalf("expected split, got %d", len(parts))
	}
	for i, p := range parts {
		if UTF16Len(p) > 4096 {
			t.Fatalf("part %d too large: %d", i, UTF16Len(p))
		}
		if !tagsBalanced(p) {
			t.Fatalf("part %d unbalanced: %q", i, p)
		}
	}
}

func TestSplit_CodeBlock(t *testing.T) {
	code := strings.Repeat("fmt.Println(\"hello\")\n", 400) // ~8400 chars
	html := "<pre><code>" + Escape(code) + "</code></pre>"
	parts := Split(html, 3900)
	if len(parts) < 2 {
		t.Fatalf("expected split, got %d", len(parts))
	}
	for i, p := range parts {
		if UTF16Len(p) > 4096 {
			t.Fatalf("part %d too large: %d", i, UTF16Len(p))
		}
		if !tagsBalanced(p) {
			t.Fatalf("part %d unbalanced: %q", i, p)
		}
		// Each part should be in a pre/code block
		if !strings.Contains(p, "<pre>") || !strings.Contains(p, "</code></pre>") {
			t.Fatalf("part %d missing pre/code: %q", i, p)
		}
	}
}

func TestSplit_EmojiUTF16(t *testing.T) {
	// Emoji are 2 UTF-16 units; splitting must not break them.
	s := strings.Repeat("😀", 2500)
	parts := Split(s, 3900)
	for i, p := range parts {
		if UTF16Len(p) > 4096 {
			t.Fatalf("part %d too large: %d", i, UTF16Len(p))
		}
		// Must be valid UTF-8 and contain only emoji
		for _, r := range p {
			if r != '😀' {
				t.Fatalf("part %d has unexpected rune %q", i, r)
			}
		}
	}
}

func TestSplit_PreservesBalance(t *testing.T) {
	html := "<b>" + strings.Repeat("word ", 1200) + "</b>"
	parts := Split(html, 500)
	if len(parts) < 2 {
		t.Fatal("expected split")
	}
	for i, p := range parts {
		if !tagsBalanced(p) {
			t.Fatalf("part %d unbalanced: %q", i, p)
		}
	}
}
