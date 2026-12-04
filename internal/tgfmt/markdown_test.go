package tgfmt

import (
	"strings"
	"testing"
)

func TestMarkdownToHTML_Basic(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "bold", in: "**bold**", want: "<b>bold</b>"},
		{name: "italic star", in: "*it*", want: "<i>it</i>"},
		{name: "italic underscore", in: "_it_", want: "<i>it</i>"},
		{name: "strike", in: "~~x~~", want: "<s>x</s>"},
		{name: "inline code", in: "`code`", want: "<code>code</code>"},
		{name: "heading", in: "## Title", want: "<b>Title</b>"},
		{name: "link", in: "[t](https://example.com)", want: "<a href=\"https://example.com\">t</a>"},
		{name: "escape html chars", in: "a < b & c > d", want: "a &lt; b &amp; c &gt; d"},
		{name: "code escapes", in: "`<b>&</b>`", want: "<code>&lt;b&gt;&amp;&lt;/b&gt;</code>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MarkdownToHTML(tt.in)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("got:\n%s\nwant contains:\n%s", got, tt.want)
			}
			if !tagsBalanced(got) {
				t.Fatalf("unbalanced tags: %q", got)
			}
		})
	}
}

func TestMarkdownToHTML_SnakeCaseAndMath(t *testing.T) {
	got := MarkdownToHTML("snake_case_name")
	if strings.Contains(got, "<i>") {
		t.Fatalf("snake_case should not become italic: %s", got)
	}
	if !strings.Contains(got, "snake_case_name") {
		t.Fatalf("missing text: %s", got)
	}

	got2 := MarkdownToHTML("2 * 3 * 4")
	if !strings.Contains(got2, "2") || !strings.Contains(got2, "3") {
		t.Fatalf("math broken: %s", got2)
	}
}

func TestMarkdownToHTML_CodeFence(t *testing.T) {
	in := "```go\nfmt.Println(\"<hi>\")\n```"
	got := MarkdownToHTML(in)
	if !strings.Contains(got, "<pre><code class=\"language-go\">") {
		t.Fatalf("missing code fence: %s", got)
	}
	if !strings.Contains(got, "fmt.Println(&quot;&lt;hi&gt;&quot;)") {
		t.Fatalf("code not escaped: %s", got)
	}
	if !tagsBalanced(got) {
		t.Fatalf("unbalanced: %s", got)
	}
}

func TestMarkdownToHTML_UnclosedFence(t *testing.T) {
	in := "```go\nfmt.Println(1)"
	got := MarkdownToHTML(in)
	if !tagsBalanced(got) {
		t.Fatalf("unbalanced: %s", got)
	}
	if !strings.Contains(got, "fmt.Println(1)") {
		t.Fatalf("missing content: %s", got)
	}
}

func TestMarkdownToHTML_ListAndBlockquote(t *testing.T) {
	in := "- a\n- b\n  - c\n\n1. one\n2. two\n\n> quote\n> line2"
	got := MarkdownToHTML(in)
	for _, want := range []string{"• a", "• b", "1. one", "2. two", "<blockquote>", "quote"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if !tagsBalanced(got) {
		t.Fatalf("unbalanced: %s", got)
	}
}

func TestMarkdownToHTML_TaskList(t *testing.T) {
	got := MarkdownToHTML("- [ ] todo\n- [x] done")
	if !strings.Contains(got, "☐") || !strings.Contains(got, "☑") {
		t.Fatalf("task list not rendered: %s", got)
	}
}

func TestMarkdownToHTML_Table(t *testing.T) {
	in := "| A | B |\n|---|---|\n| 1 | 2 |"
	got := MarkdownToHTML(in)
	if !strings.Contains(got, "<pre>") && !strings.Contains(got, "• ") {
		t.Fatalf("table not rendered: %s", got)
	}
	if !tagsBalanced(got) {
		t.Fatalf("unbalanced: %s", got)
	}
}

func TestMarkdownToHTML_UnsafeLink(t *testing.T) {
	got := MarkdownToHTML("[x](javascript:alert(1))")
	if strings.Contains(strings.ToLower(got), "href=\"javascript:") {
		t.Fatalf("unsafe link allowed: %s", got)
	}
	if !tagsBalanced(got) {
		t.Fatalf("unbalanced: %s", got)
	}
}

func TestMarkdownToHTML_RawHTML(t *testing.T) {
	got := MarkdownToHTML("<script>alert(1)</script> <b>bad</b>")
	if strings.Contains(got, "<script>") || strings.Contains(got, "<b>bad</b>") {
		t.Fatalf("raw HTML passed through: %s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("raw HTML not escaped: %s", got)
	}
}

func TestMarkdownToHTML_InvalidUTF8(t *testing.T) {
	got := MarkdownToHTML("hello \xff world")
	if !tagsBalanced(got) {
		t.Fatalf("unbalanced: %s", got)
	}
	if got == "" {
		t.Fatal("empty output")
	}
}

func FuzzMarkdownToHTML(f *testing.F) {
	seeds := []string{
		"**bold** _it_ `code`",
		"```go\nfmt.Println(1)\n```",
		"- a\n  - b\n- c",
		"|a|b|\n|-|-|\n|1|2|",
		"> quote\n> line",
		"[link](https://example.com)",
		"<script>alert(1)</script>",
		"## Heading\n\nparagraph",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic: %v", r)
			}
		}()
		got := MarkdownToHTML(s)
		if !tagsBalanced(got) {
			t.Fatalf("unbalanced tags for input %q: %q", s, got)
		}
	})
}
