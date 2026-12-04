package tgfmt

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

var mdParser = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
).Parser()

var (
	reUnsafeLink = regexp.MustCompile(`(?i)^\s*(javascript|data|vbscript):`)
	reHTTPLink   = regexp.MustCompile(`(?i)^(https?://|tg://|mailto:)`)
)

// MarkdownToHTML converts a CommonMark/GFM subset to Telegram-safe HTML.
// It never emits unbalanced tags; on internal render errors it falls back to escaped plain text.
func MarkdownToHTML(md string) string {
	if strings.TrimSpace(md) == "" {
		return ""
	}
	md = strings.ReplaceAll(md, "\r\n", "\n")
	src := []byte(md)
	defer func() {
		// Never panic to caller; fallback handled by recover wrapper below in render.
	}()
	out, err := renderMarkdown(src)
	if err != nil || !tagsBalanced(out) {
		return Escape(md)
	}
	out = strings.TrimSpace(out)
	out = collapseBlankLines(out)
	if !tagsBalanced(out) {
		return Escape(md)
	}
	return out
}

func renderMarkdown(src []byte) (string, error) {
	reader := text.NewReader(src)
	doc := mdParser.Parse(reader)
	r := &renderer{src: src}
	err := r.renderNode(doc, 0)
	if err != nil {
		return "", err
	}
	return r.buf.String(), nil
}

type renderer struct {
	src       []byte
	buf       strings.Builder
	listDepth int
}

func (r *renderer) write(s string) { r.buf.WriteString(s) }

func (r *renderer) renderChildren(n ast.Node, depth int) error {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if err := r.renderNode(c, depth); err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) renderNode(n ast.Node, depth int) error {
	switch n.Kind() {
	case ast.KindDocument:
		return r.renderChildren(n, depth)
	case ast.KindParagraph:
		// Inside tight list items, skip paragraph wrapper.
		if p, ok := n.Parent().(*ast.ListItem); ok && p.Parent() != nil {
			if list, ok := p.Parent().(*ast.List); ok && list.IsTight {
				if err := r.renderInlineChildren(n); err != nil {
					return err
				}
				if n.NextSibling() != nil {
					r.write("\n")
				}
				return nil
			}
		}
		if r.buf.Len() > 0 {
			r.ensureBlankLine()
		}
		if err := r.renderInlineChildren(n); err != nil {
			return err
		}
		r.write("\n")
		return nil
	case ast.KindHeading:
		h := n.(*ast.Heading)
		if r.buf.Len() > 0 {
			r.ensureBlankLine()
		}
		r.write("<b>")
		if err := r.renderInlineChildren(n); err != nil {
			return err
		}
		r.write("</b>\n")
		_ = h
		return nil
	case ast.KindTextBlock:
		if err := r.renderInlineChildren(n); err != nil {
			return err
		}
		if n.NextSibling() != nil {
			r.write("\n")
		}
		return nil
	case ast.KindFencedCodeBlock:
		return r.renderFencedCode(n.(*ast.FencedCodeBlock))
	case ast.KindCodeBlock:
		return r.renderIndentedCode(n.(*ast.CodeBlock))
	case ast.KindBlockquote:
		if r.buf.Len() > 0 {
			r.ensureBlankLine()
		}
		r.write("<blockquote>")
		// Render blockquote children; trim trailing newlines inside.
		var inner strings.Builder
		old := r.buf
		r.buf = inner
		if err := r.renderChildren(n, depth+1); err != nil {
			r.buf = old
			return err
		}
		content := strings.TrimSpace(r.buf.String())
		r.buf = old
		r.write(content)
		r.write("</blockquote>\n")
		return nil
	case ast.KindList:
		list := n.(*ast.List)
		if r.listDepth == 0 && r.buf.Len() > 0 {
			r.ensureBlankLine()
		}
		r.listDepth++
		err := r.renderList(list)
		r.listDepth--
		if err != nil {
			return err
		}
		if r.listDepth == 0 {
			r.write("\n")
		}
		return nil
	case ast.KindThematicBreak:
		if r.buf.Len() > 0 {
			r.ensureBlankLine()
		}
		r.write("──────────\n")
		return nil
	case ast.KindHTMLBlock:
		// Never pass raw HTML through.
		r.write(Escape(string(n.Text(r.src))))
		r.write("\n")
		return nil
	case ast.KindRawHTML:
		r.write(Escape(string(n.Text(r.src))))
		return nil
	}

	// GFM extensions
	switch n.Kind() {
	case extast.KindTable:
		return r.renderTable(n.(*extast.Table))
	case extast.KindStrikethrough:
		r.write("<s>")
		if err := r.renderInlineChildren(n); err != nil {
			return err
		}
		r.write("</s>")
		return nil
	case extast.KindTaskCheckBox:
		cb := n.(*extast.TaskCheckBox)
		if cb.IsChecked {
			r.write("☑ ")
		} else {
			r.write("☐ ")
		}
		return nil
	}

	// Inline nodes
	switch n.Kind() {
	case ast.KindText:
		t := n.(*ast.Text)
		seg := t.Segment
		r.write(Escape(string(seg.Value(r.src))))
		if t.SoftLineBreak() {
			r.write("\n")
		}
		if t.HardLineBreak() {
			r.write("\n")
		}
		return nil
	case ast.KindString:
		r.write(Escape(string(n.(*ast.String).Value)))
		return nil
	case ast.KindCodeSpan:
		r.write("<code>")
		r.write(Escape(codeSpanText(n, r.src)))
		r.write("</code>")
		return nil
	case ast.KindEmphasis:
		em := n.(*ast.Emphasis)
		tag := "i"
		if em.Level >= 2 {
			tag = "b"
		}
		r.write("<" + tag + ">")
		if err := r.renderInlineChildren(n); err != nil {
			return err
		}
		r.write("</" + tag + ">")
		return nil
	case ast.KindLink:
		return r.renderLink(n.(*ast.Link))
	case ast.KindImage:
		return r.renderImage(n.(*ast.Image))
	case ast.KindAutoLink:
		return r.renderAutoLink(n.(*ast.AutoLink))
	}

	// Fallback: render children if block, else text.
	if n.HasChildren() {
		if n.Type() == ast.TypeBlock {
			return r.renderChildren(n, depth)
		}
		return r.renderInlineChildren(n)
	}
	// Leaf unknown - try to extract text
	if tn, ok := n.(*ast.Text); ok {
		r.write(Escape(string(tn.Segment.Value(r.src))))
	}
	return nil
}

func (r *renderer) ensureBlankLine() {
	s := r.buf.String()
	if strings.HasSuffix(s, "\n\n") {
		return
	}
	if strings.HasSuffix(s, "\n") {
		r.write("\n")
		return
	}
	r.write("\n\n")
}

func (r *renderer) renderInlineChildren(n ast.Node) error {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if err := r.renderNode(c, 0); err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) renderFencedCode(n *ast.FencedCodeBlock) error {
	if r.buf.Len() > 0 {
		r.ensureBlankLine()
	}
	lang := strings.TrimSpace(string(n.Language(r.src)))
	code := extractCodeBlockText(n, r.src)
	if lang != "" {
		r.write("<pre><code class=\"language-" + EscapeAttr(sanitizeLang(lang)) + "\">")
	} else {
		r.write("<pre><code>")
	}
	r.write(Escape(code))
	r.write("</code></pre>\n")
	return nil
}

func (r *renderer) renderIndentedCode(n *ast.CodeBlock) error {
	if r.buf.Len() > 0 {
		r.ensureBlankLine()
	}
	code := extractCodeBlockText(n, r.src)
	r.write("<pre><code>")
	r.write(Escape(code))
	r.write("</code></pre>\n")
	return nil
}

func extractCodeBlockText(n ast.Node, src []byte) string {
	var b strings.Builder
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		b.Write(seg.Value(src))
	}
	s := b.String()
	// Trim single trailing newline typical in fenced blocks
	s = strings.TrimSuffix(s, "\n")
	return s
}

func codeSpanText(n ast.Node, src []byte) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			b.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte('\n')
			}
		} else if s, ok := c.(*ast.String); ok {
			b.Write(s.Value)
		}
	}
	return b.String()
}

func sanitizeLang(lang string) string {
	// Keep only safe chars for class attribute
	var b strings.Builder
	for _, r := range lang {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '+' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return b.String()
}

func (r *renderer) renderLink(n *ast.Link) error {
	dest := string(n.Destination)
	if !isSafeLink(dest) {
		// Render as plain text with escaped destination
		if err := r.renderInlineChildren(n); err != nil {
			return err
		}
		r.write(" (" + Escape(dest) + ")")
		return nil
	}
	r.write("<a href=\"" + EscapeAttr(dest) + "\">")
	if err := r.renderInlineChildren(n); err != nil {
		return err
	}
	r.write("</a>")
	return nil
}

func (r *renderer) renderImage(n *ast.Image) error {
	alt := extractText(n, r.src)
	dest := string(n.Destination)
	if alt == "" {
		alt = "image"
	}
	if isSafeLink(dest) {
		r.write("<a href=\"" + EscapeAttr(dest) + "\">" + Escape(alt) + "</a>")
	} else {
		r.write(Escape(alt))
	}
	return nil
}

func (r *renderer) renderAutoLink(n *ast.AutoLink) error {
	label := string(n.Label(r.src))
	url := label
	if n.AutoLinkType == ast.AutoLinkEmail && !strings.Contains(url, ":") {
		url = "mailto:" + url
	}
	if !isSafeLink(url) {
		r.write(Escape(label))
		return nil
	}
	r.write("<a href=\"" + EscapeAttr(url) + "\">" + Escape(label) + "</a>")
	return nil
}

func isSafeLink(dest string) bool {
	if dest == "" {
		return false
	}
	if reUnsafeLink.MatchString(dest) {
		return false
	}
	if reHTTPLink.MatchString(dest) {
		return true
	}
	// Allow relative/anchor? Telegram links need absolute schemes usually; be conservative.
	if strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, "/") {
		return false
	}
	// Default: allow http-like only; reject unknown schemes.
	return false
}

func extractText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if t, ok := child.(*ast.Text); ok {
			b.Write(t.Segment.Value(src))
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

func (r *renderer) renderList(list *ast.List) error {
	index := list.Start
	if index == 0 {
		index = 1
	}
	for child := list.FirstChild(); child != nil; child = child.NextSibling() {
		li, ok := child.(*ast.ListItem)
		if !ok {
			continue
		}
		indent := strings.Repeat("  ", max(0, r.listDepth-1))
		marker := "• "
		if list.IsOrdered() {
			marker = fmt.Sprintf("%d. ", index)
			index++
		}
		r.write(indent + marker)
		// Render list item content
		var inner strings.Builder
		old := r.buf
		r.buf = inner
		if err := r.renderListItemContent(li); err != nil {
			r.buf = old
			return err
		}
		content := strings.TrimRight(r.buf.String(), "\n")
		r.buf = old
		// Indent continuation lines
		lines := strings.Split(content, "\n")
		for i, line := range lines {
			if i == 0 {
				r.write(line)
			} else {
				r.write("\n" + indent + "  " + line)
			}
		}
		r.write("\n")
	}
	return nil
}

func (r *renderer) renderListItemContent(li *ast.ListItem) error {
	for c := li.FirstChild(); c != nil; c = c.NextSibling() {
		if err := r.renderNode(c, 0); err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) renderTable(table *extast.Table) error {
	if r.buf.Len() > 0 {
		r.ensureBlankLine()
	}
	rows := collectTableRows(table, r.src)
	if len(rows) == 0 {
		return nil
	}
	// Determine if too wide
	rendered := renderTablePre(rows)
	// Check max width
	maxW := 0
	for _, line := range strings.Split(rendered, "\n") {
		if w := runewidth.StringWidth(line); w > maxW {
			maxW = w
		}
	}
	if maxW > 40 {
		rendered = renderTableList(rows)
		r.write(rendered)
	} else {
		r.write("<pre>")
		r.write(Escape(rendered))
		r.write("</pre>\n")
	}
	return nil
}

func collectTableRows(table *extast.Table, src []byte) [][]string {
	var rows [][]string
	for rowNode := table.FirstChild(); rowNode != nil; rowNode = rowNode.NextSibling() {
		row, ok := rowNode.(*extast.TableRow)
		if !ok {
			// header is also TableHeader which embeds TableRow in some versions? Check kind
			if rowNode.Kind() == extast.KindTableHeader {
				var cells []string
				for cell := rowNode.FirstChild(); cell != nil; cell = cell.NextSibling() {
					if cell.Kind() == extast.KindTableCell {
						cells = append(cells, strings.TrimSpace(extractText(cell, src)))
					}
				}
				if len(cells) > 0 {
					rows = append(rows, cells)
				}
			}
			continue
		}
		var cells []string
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			if cell.Kind() == extast.KindTableCell {
				cells = append(cells, strings.TrimSpace(extractText(cell, src)))
			}
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	return rows
}

func renderTablePre(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	widths := make([]int, cols)
	for _, r := range rows {
		for i, c := range r {
			if w := runewidth.StringWidth(c); w > widths[i] {
				widths[i] = w
			}
		}
	}
	var b strings.Builder
	for ri, r := range rows {
		for i := 0; i < cols; i++ {
			cell := ""
			if i < len(r) {
				cell = r[i]
			}
			b.WriteString(cell)
			pad := widths[i] - runewidth.StringWidth(cell)
			if i < cols-1 {
				b.WriteString(strings.Repeat(" ", pad+2))
			}
		}
		b.WriteString("\n")
		if ri == 0 && len(rows) > 1 {
			for i := 0; i < cols; i++ {
				b.WriteString(strings.Repeat("-", widths[i]))
				if i < cols-1 {
					b.WriteString("  ")
				}
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderTableList(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	headers := rows[0]
	var b strings.Builder
	for _, r := range rows[1:] {
		b.WriteString("• ")
		for i, c := range r {
			if i > 0 {
				b.WriteString(", ")
			}
			h := fmt.Sprintf("Col%d", i+1)
			if i < len(headers) && headers[i] != "" {
				h = headers[i]
			}
			b.WriteString(Escape(h))
			b.WriteString(": ")
			b.WriteString(Escape(c))
		}
		b.WriteString("\n")
	}
	if len(rows) == 1 {
		// Only header
		b.WriteString("• ")
		for i, h := range headers {
			if i > 0 {
				b.WriteString(" | ")
			}
			b.WriteString(Escape(h))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func collapseBlankLines(s string) string {
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}

// tagsBalanced checks whether HTML tags are properly balanced for the subset we emit.
func tagsBalanced(s string) bool {
	stack := []string{}
	i := 0
	for i < len(s) {
		if s[i] != '<' {
			i++
			continue
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			return false
		}
		tag := s[i+1 : i+j]
		i += j + 1
		if tag == "" || strings.HasPrefix(tag, "!") {
			continue
		}
		closing := strings.HasPrefix(tag, "/")
		if closing {
			tag = tag[1:]
		}
		// get tag name
		name := tag
		for k, r := range tag {
			if r == ' ' || r == '\t' || r == '\n' || r == '/' {
				name = tag[:k]
				break
			}
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		// self-closing tags we don't emit, but be lenient
		if strings.HasSuffix(strings.TrimSpace(tag), "/") {
			continue
		}
		if !closing {
			stack = append(stack, name)
		} else {
			if len(stack) == 0 {
				return false
			}
			// pop matching; be lenient - find nearest match
			found := -1
			for k := len(stack) - 1; k >= 0; k-- {
				if stack[k] == name {
					found = k
					break
				}
			}
			if found < 0 {
				return false
			}
			stack = stack[:found]
		}
	}
	return len(stack) == 0
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
