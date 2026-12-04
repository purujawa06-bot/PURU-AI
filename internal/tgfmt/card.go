package tgfmt

import (
	"fmt"
	"strings"
)

// Card builds consistent Telegram HTML command cards.
type Card struct {
	b strings.Builder
}

// NewCard creates a card with a title line.
func NewCard(emoji, title string) *Card {
	c := &Card{}
	if emoji != "" {
		c.b.WriteString(emoji)
		c.b.WriteString(" ")
	}
	c.b.WriteString("<b>")
	c.b.WriteString(Escape(title))
	c.b.WriteString("</b>")
	return c
}

// Subtitle adds an italic subtitle.
func (c *Card) Subtitle(s string) *Card {
	if strings.TrimSpace(s) == "" {
		return c
	}
	c.b.WriteString("\n<i>")
	c.b.WriteString(Escape(s))
	c.b.WriteString("</i>")
	return c
}

// Blank adds a blank line.
func (c *Card) Blank() *Card {
	c.b.WriteString("\n")
	return c
}

// Line adds a plain escaped line.
func (c *Card) Line(s string) *Card {
	c.b.WriteString("\n")
	c.b.WriteString(Escape(s))
	return c
}

// Raw adds raw HTML (caller must ensure it is safe/balanced).
func (c *Card) Raw(html string) *Card {
	c.b.WriteString("\n")
	c.b.WriteString(html)
	return c
}

// Field adds a "Label: value" line. Value is escaped.
func (c *Card) Field(label, value string) *Card {
	c.b.WriteString("\n<b>")
	c.b.WriteString(Escape(label))
	c.b.WriteString(":</b> ")
	c.b.WriteString(Escape(value))
	return c
}

// FieldCode adds a "Label: <code>value</code>" line.
func (c *Card) FieldCode(label, value string) *Card {
	c.b.WriteString("\n<b>")
	c.b.WriteString(Escape(label))
	c.b.WriteString(":</b> <code>")
	c.b.WriteString(Escape(value))
	c.b.WriteString("</code>")
	return c
}

// Section adds a section header.
func (c *Card) Section(title string) *Card {
	c.b.WriteString("\n\n<b>")
	c.b.WriteString(Escape(title))
	c.b.WriteString("</b>")
	return c
}

// Item adds a bullet item.
func (c *Card) Item(s string) *Card {
	c.b.WriteString("\n• ")
	c.b.WriteString(Escape(s))
	return c
}

// ItemRaw adds a bullet item with raw HTML content.
func (c *Card) ItemRaw(html string) *Card {
	c.b.WriteString("\n• ")
	c.b.WriteString(html)
	return c
}

// StatusItem adds a status bullet.
func (c *Card) StatusItem(status, s string) *Card {
	c.b.WriteString("\n")
	c.b.WriteString(status)
	c.b.WriteString(" ")
	c.b.WriteString(Escape(s))
	return c
}

// Footer adds an italic footer/hint.
func (c *Card) Footer(s string) *Card {
	if strings.TrimSpace(s) == "" {
		return c
	}
	c.b.WriteString("\n\n<i>")
	c.b.WriteString(Escape(s))
	c.b.WriteString("</i>")
	return c
}

// String returns the card HTML.
func (c *Card) String() string {
	return strings.TrimSpace(c.b.String())
}

// Fmt is a helper for formatted escaped field values.
func Fmt(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}
