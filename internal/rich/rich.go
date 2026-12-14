package rich

import (
	"fmt"

	formathtml "github.com/i-execute/GTG/html"
	"github.com/i-execute/GTG/tl"
)

// ParseHTML parses HTML containing standard Telegram tags plus
// <tg-emoji emoji-id="...">fallback</tg-emoji> into plain text and MTProto
// MessageEntity values (including messageEntityCustomEmoji and expandable
// messageEntityBlockquote).
func ParseHTML(source string) (string, []any, error) {
	doc, err := formathtml.Parse(NormalizeTGEmoji(source))
	if err != nil {
		return "", nil, fmt.Errorf("rich: parse html: %w", err)
	}
	entities := make([]any, 0, len(doc.Entities))
	for _, ent := range doc.Entities {
		entities = append(entities, ent)
	}
	return doc.Text, entities, nil
}

// --- Layer 236 RichText constructors ---

func Plain(s string) tl.Dynamic {
	return tl.Dynamic{Name: "textPlain", Fields: map[string]any{"text": s}}
}

func Bold(inner tl.Dynamic) tl.Dynamic {
	return tl.Dynamic{Name: "textBold", Fields: map[string]any{"text": inner}}
}

func Italic(inner tl.Dynamic) tl.Dynamic {
	return tl.Dynamic{Name: "textItalic", Fields: map[string]any{"text": inner}}
}

func Code(inner tl.Dynamic) tl.Dynamic {
	return tl.Dynamic{Name: "textFixed", Fields: map[string]any{"text": inner}}
}

func Spoiler(inner tl.Dynamic) tl.Dynamic {
	return tl.Dynamic{Name: "textSpoiler", Fields: map[string]any{"text": inner}}
}

func Link(label tl.Dynamic, url string) tl.Dynamic {
	return tl.Dynamic{
		Name: "textUrl",
		Fields: map[string]any{
			"text":       label,
			"url":        url,
			"webpage_id": int64(0),
		},
	}
}

func Emoji(e CustomEmoji) tl.Dynamic {
	return e.RichText()
}

// Date builds a Bot API 9.5+ textDate#a5b45e2b RichText node.
func Date(unixSec int32, label string, relative, shortDate, shortTime bool) tl.Dynamic {
	flags := int32(0)
	fields := map[string]any{
		"text": Plain(label),
		"date": unixSec,
	}
	if relative {
		flags |= 1 << 0
		fields["relative"] = true
	}
	if shortTime {
		flags |= 1 << 1
		fields["short_time"] = true
	}
	if shortDate {
		flags |= 1 << 3
		fields["short_date"] = true
	}
	fields["flags"] = flags
	return tl.Dynamic{Name: "textDate", Fields: fields}
}

// TonAddress builds a Bot API 10.4 textTonAddress#3cd2a36a RichText node.
func TonAddress(address string) tl.Dynamic {
	return tl.Dynamic{Name: "textTonAddress", Fields: map[string]any{"text": Plain(address)}}
}

// TextButton builds a Bot API 10.3 inline button embedded inside RichText (textButton#afc79cd6).
func TextButton(label tl.Dynamic, btnType tl.Dynamic, style ButtonStyle, asLink bool) tl.Dynamic {
	flags := int32(0)
	fields := map[string]any{
		"text": label,
		"type": btnType,
	}
	if style != StyleDefault || asLink {
		sf := int32(0)
		sFields := map[string]any{}
		switch style {
		case StylePrimary:
			sf |= 1 << 0
			sFields["bg_primary"] = true
		case StyleDanger:
			sf |= 1 << 1
			sFields["bg_danger"] = true
		case StyleSuccess:
			sf |= 1 << 2
			sFields["bg_success"] = true
		}
		if asLink {
			sf |= 1 << 3
			sFields["link"] = true
		}
		sFields["flags"] = sf
		flags |= 1 << 0
		fields["style"] = tl.Dynamic{Name: "richButtonStyle", Fields: sFields}
	}
	fields["flags"] = flags
	return tl.Dynamic{Name: "textButton", Fields: fields}
}

func Concat(parts ...tl.Dynamic) tl.Dynamic {
	items := make([]any, 0, len(parts))
	for _, p := range parts {
		items = append(items, p)
	}
	return tl.Dynamic{Name: "textConcat", Fields: map[string]any{"texts": items}}
}

// --- Layer 236 InputRichMessage builder ---

// Message builds a Telegram Layer 236 InputRichMessage (blocks-based) together
// with an optional HTML/plain fallback string for clients or methods that also
// populate the legacy message/entities fields.
type Message struct {
	blocks     []any
	fallback   string
	noAutoLink bool
	rtl        bool
}

func NewMessage() *Message {
	return &Message{}
}

func (m *Message) NoAutoLink() *Message {
	m.noAutoLink = true
	return m
}

func (m *Message) FallbackHTML(html string) *Message {
	m.fallback = html
	return m
}

func (m *Message) Title(parts ...tl.Dynamic) *Message {
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockHeading1",
		Fields: map[string]any{"text": wrapRichText(parts...)},
	})
	return m
}

func (m *Message) Subtitle(parts ...tl.Dynamic) *Message {
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockHeading3",
		Fields: map[string]any{"text": wrapRichText(parts...)},
	})
	return m
}

func (m *Message) Header(parts ...tl.Dynamic) *Message {
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockHeading2",
		Fields: map[string]any{"text": wrapRichText(parts...)},
	})
	return m
}

func (m *Message) Paragraph(parts ...tl.Dynamic) *Message {
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockParagraph",
		Fields: map[string]any{"text": wrapRichText(parts...)},
	})
	return m
}

func (m *Message) Blockquote(collapsed bool, caption tl.Dynamic, parts ...tl.Dynamic) *Message {
	flags := int32(0)
	fields := map[string]any{
		"text":    wrapRichText(parts...),
		"caption": caption,
	}
	if collapsed {
		flags |= 1 << 0
		fields["collapsed"] = true
	}
	fields["flags"] = flags
	m.blocks = append(m.blocks, tl.Dynamic{Name: "pageBlockBlockquote", Fields: fields})
	return m
}

func (m *Message) CodeBlock(language, code string) *Message {
	m.blocks = append(m.blocks, tl.Dynamic{
		Name: "pageBlockPreformatted",
		Fields: map[string]any{
			"text":     Plain(code),
			"language": language,
		},
	})
	return m
}

func (m *Message) Divider() *Message {
	m.blocks = append(m.blocks, tl.Dynamic{Name: "pageBlockDivider", Fields: map[string]any{}})
	return m
}

// Thinking appends a Bot API 10.2+ AI reasoning block (pageBlockThinking#3c29a3e2).
func (m *Message) Thinking(parts ...tl.Dynamic) *Message {
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockThinking",
		Fields: map[string]any{"text": wrapRichText(parts...)},
	})
	return m
}

// TableCell represents one cell inside a Layer 236 RichMessage pageBlockTable.
type TableCell struct {
	Text   tl.Dynamic
	Header bool
	Center bool
	Right  bool
}

// Table appends a Bot API 10.2/10.3 structured table (pageBlockTable#bf4dea82).
func (m *Message) Table(title string, bordered, striped, compact bool, rows [][]TableCell) *Message {
	flags := int32(0)
	fields := map[string]any{
		"title": Plain(title),
	}
	if bordered {
		flags |= 1 << 0
		fields["bordered"] = true
	}
	if striped {
		flags |= 1 << 1
		fields["striped"] = true
	}
	if compact {
		flags |= 1 << 2
		fields["compact"] = true
	}
	tlRows := make([]any, 0, len(rows))
	for _, row := range rows {
		tlCells := make([]any, 0, len(row))
		for _, cell := range row {
			cf := int32(1 << 7) // text present
			cFields := map[string]any{"text": cell.Text}
			if cell.Header {
				cf |= 1 << 0
				cFields["header"] = true
			}
			if cell.Center {
				cf |= 1 << 3
				cFields["align_center"] = true
			}
			if cell.Right {
				cf |= 1 << 4
				cFields["align_right"] = true
			}
			cFields["flags"] = cf
			tlCells = append(tlCells, tl.Dynamic{Name: "pageTableCell", Fields: cFields})
		}
		tlRows = append(tlRows, tl.Dynamic{Name: "pageTableRow", Fields: map[string]any{"cells": tlCells}})
	}
	fields["flags"] = flags
	fields["rows"] = tlRows
	m.blocks = append(m.blocks, tl.Dynamic{Name: "pageBlockTable", Fields: fields})
	return m
}

func (m *Message) List(items ...tl.Dynamic) *Message {
	listItems := make([]any, 0, len(items))
	for _, it := range items {
		listItems = append(listItems, tl.Dynamic{
			Name: "pageListItemText",
			Fields: map[string]any{
				"flags": int32(0),
				"text":  it,
			},
		})
	}
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockList",
		Fields: map[string]any{"items": listItems},
	})
	return m
}

// CheckItem describes one Layer 236 checkbox item inside pageBlockList.
type CheckItem struct {
	Text    tl.Dynamic
	Checked bool
}

// Checklist appends a Layer 236 native checkbox list (pageListItemText#2f58683c
// with checkbox:flags.0?true and optional checked:flags.1?true).
func (m *Message) Checklist(items ...CheckItem) *Message {
	listItems := make([]any, 0, len(items))
	for _, it := range items {
		flags := int32(1 << 0) // checkbox
		fields := map[string]any{
			"checkbox": true,
			"text":     it.Text,
		}
		if it.Checked {
			flags |= 1 << 1 // checked
			fields["checked"] = true
		}
		fields["flags"] = flags
		listItems = append(listItems, tl.Dynamic{
			Name:   "pageListItemText",
			Fields: fields,
		})
	}
	m.blocks = append(m.blocks, tl.Dynamic{
		Name:   "pageBlockList",
		Fields: map[string]any{"items": listItems},
	})
	return m
}

// BuildTL produces an inputRichMessage#e4c449fc TL object.
func (m *Message) BuildTL() tl.Dynamic {
	flags := int32(0)
	fields := map[string]any{
		"blocks": m.blocks,
	}
	if m.rtl {
		flags |= 1 << 0
		fields["rtl"] = true
	}
	if m.noAutoLink {
		flags |= 1 << 1
		fields["noautolink"] = true
	}
	fields["flags"] = flags
	return tl.Dynamic{Name: "inputRichMessage", Fields: fields}
}

// InputHTML builds an inputRichMessageHTML#dacb836a directly from HTML
// (convenient for server-parsed RichMessage formatting).
func InputHTML(html string, noAutoLink bool) tl.Dynamic {
	flags := int32(0)
	fields := map[string]any{"html": html}
	if noAutoLink {
		flags |= 1 << 1
		fields["noautolink"] = true
	}
	fields["flags"] = flags
	return tl.Dynamic{Name: "inputRichMessageHTML", Fields: fields}
}

// RawFallbackHTML returns the raw HTML fallback string if configured.
func (m *Message) RawFallbackHTML() string {
	return m.fallback
}

// FallbackText returns the parsed fallback message text + entities (for
// populating messages.sendMessage alongside rich_message).
func (m *Message) FallbackText() (string, []any, error) {
	if m.fallback == "" {
		return "", nil, nil
	}
	return ParseHTML(m.fallback)
}

func wrapRichText(parts ...tl.Dynamic) tl.Dynamic {
	if len(parts) == 0 {
		return tl.Dynamic{Name: "textEmpty", Fields: map[string]any{}}
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return Concat(parts...)
}
