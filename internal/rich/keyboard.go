package rich

import "github.com/i-execute/GTG/tl"

// ButtonStyle maps to Telegram Layer 236 keyboardButtonStyle#4fdd3430.
//
// Restrained color policy (avoid rainbow keyboards):
//   - StyleDefault (70-85% of buttons): standard options, navigation ("Back", "Settings", "Help", "Refresh").
//   - StyleSuccess (max 1 per screen): visual hint for the recommended / best option (e.g. "SBP • 0% fee", "Confirm", "Start").
//   - StylePrimary (0-1 per screen): main CTA / navigation focus (e.g. "Open Mini App"); avoid pairing with StyleSuccess unless needed.
//   - StyleDanger (only when destructive): "Delete", "Cancel", "Stop", "Reset".
type ButtonStyle uint8

const (
	StyleDefault ButtonStyle = iota
	StylePrimary
	StyleDanger
	StyleSuccess
)

// InlineButton configures a single Layer 236 keyboardInlineButton#11c1a322.
type InlineButton struct {
	Text   string
	Style  ButtonStyle
	IconID int64
	Type   tl.Dynamic
}

func CallbackButton(text, data string, style ButtonStyle, iconID int64) InlineButton {
	return InlineButton{
		Text:   text,
		Style:  style,
		IconID: iconID,
		Type: tl.Dynamic{
			Name: "inlineButtonTypeCallback",
			Fields: map[string]any{
				"flags": int32(0),
				"data":  []byte(data),
			},
		},
	}
}

func URLButton(text, targetURL string, style ButtonStyle, iconID int64) InlineButton {
	return InlineButton{
		Text:   text,
		Style:  style,
		IconID: iconID,
		Type: tl.Dynamic{
			Name:   "inlineButtonTypeUrl",
			Fields: map[string]any{"url": targetURL},
		},
	}
}

func WebAppButton(text, webAppURL string, style ButtonStyle, iconID int64) InlineButton {
	return InlineButton{
		Text:   text,
		Style:  style,
		IconID: iconID,
		Type: tl.Dynamic{
			Name:   "inlineButtonTypeWebView",
			Fields: map[string]any{"url": webAppURL},
		},
	}
}

func SwitchInlineButton(text, query string, samePeer bool, peerTypes []string, style ButtonStyle, iconID int64) InlineButton {
	flags := int32(0)
	fields := map[string]any{"query": query}
	if samePeer {
		flags |= 1 << 0
		fields["same_peer"] = true
	}
	if len(peerTypes) > 0 {
		flags |= 1 << 1
		pts := make([]any, 0, len(peerTypes))
		for _, pt := range peerTypes {
			pts = append(pts, tl.Dynamic{Name: pt, Fields: map[string]any{}})
		}
		fields["peer_types"] = pts
	}
	fields["flags"] = flags
	return InlineButton{
		Text:   text,
		Style:  style,
		IconID: iconID,
		Type: tl.Dynamic{
			Name:   "inlineButtonTypeSwitchInline",
			Fields: fields,
		},
	}
}

func CopyButton(text, copyText string, style ButtonStyle, iconID int64) InlineButton {
	return InlineButton{
		Text:   text,
		Style:  style,
		IconID: iconID,
		Type: tl.Dynamic{
			Name:   "inlineButtonTypeCopy",
			Fields: map[string]any{"copy_text": copyText},
		},
	}
}

// DisabledButton builds a Bot API 10.3 non-interactive inline button (inlineButtonTypeDisabled).
func DisabledButton(text string, iconID int64) InlineButton {
	return InlineButton{
		Text:   text,
		IconID: iconID,
		Type:   tl.Dynamic{Name: "inlineButtonTypeDisabled", Fields: map[string]any{}},
	}
}

// --- Semantic button helpers (restrained color policy) ---

// RecommendedCallback marks the single best / suggested option in green
// (e.g. best payment rail like SBP, confirm purchase, start service).
func RecommendedCallback(text, data string, iconID int64) InlineButton {
	return CallbackButton(text, data, StyleSuccess, iconID)
}

// RecommendedURL marks a recommended external/payment link in green.
func RecommendedURL(text, targetURL string, iconID int64) InlineButton {
	return URLButton(text, targetURL, StyleSuccess, iconID)
}

// PrimaryCallback marks the primary navigation CTA in blue.
func PrimaryCallback(text, data string, iconID int64) InlineButton {
	return CallbackButton(text, data, StylePrimary, iconID)
}

// PrimaryWebApp marks a Mini App primary launch CTA in blue.
func PrimaryWebApp(text, webAppURL string, iconID int64) InlineButton {
	return WebAppButton(text, webAppURL, StylePrimary, iconID)
}

// DangerCallback marks destructive or cancel actions in red ("Delete", "Cancel", "Stop").
func DangerCallback(text, data string, iconID int64) InlineButton {
	return CallbackButton(text, data, StyleDanger, iconID)
}

// NeutralCallback builds a clean uncolored button with an adaptive white icon.
func NeutralCallback(text, data string, iconID int64) InlineButton {
	return CallbackButton(text, data, StyleDefault, iconID)
}

// NeutralURL builds an uncolored URL button with an adaptive white icon.
func NeutralURL(text, targetURL string, iconID int64) InlineButton {
	return URLButton(text, targetURL, StyleDefault, iconID)
}

// NeutralCopy builds an uncolored copy-text button with an adaptive white icon.
func NeutralCopy(text, copyText string, iconID int64) InlineButton {
	return CopyButton(text, copyText, StyleDefault, iconID)
}

// NeutralSwitchInline builds an uncolored inline-switch button with an adaptive white icon.
func NeutralSwitchInline(text, query string, samePeer bool, peerTypes []string, iconID int64) InlineButton {
	return SwitchInlineButton(text, query, samePeer, peerTypes, StyleDefault, iconID)
}

// Keyboard builds a Layer 236 replyInlineMarkup#b2b15770.
type Keyboard struct {
	rows       [][]InlineButton
	forceReply bool
}

func NewKeyboard() *Keyboard {
	return &Keyboard{}
}

func (k *Keyboard) ForceReply() *Keyboard {
	k.forceReply = true
	return k
}

func (k *Keyboard) Row(buttons ...InlineButton) *Keyboard {
	if len(buttons) > 0 {
		k.rows = append(k.rows, buttons)
	}
	return k
}

// AccentStats counts buttons per visual style for UI restraint checks.
func (k *Keyboard) AccentStats() (success, primary, danger, neutral int) {
	for _, row := range k.rows {
		for _, btn := range row {
			switch btn.Style {
			case StyleSuccess:
				success++
			case StylePrimary:
				primary++
			case StyleDanger:
				danger++
			default:
				neutral++
			}
		}
	}
	return
}

// EnforceRestraint caps non-destructive colored accent buttons (StyleSuccess +
// StylePrimary) on a single keyboard to maxAccents (recommended: 1 or 2) so
// menus stay clean and color remains a meaningful hint rather than visual noise.
// StyleSuccess takes priority over StylePrimary; StyleDanger is preserved.
func (k *Keyboard) EnforceRestraint(maxAccents int) *Keyboard {
	if maxAccents < 0 {
		maxAccents = 0
	}
	used := 0
	// First pass: keep green recommended hints (up to maxAccents).
	for r := range k.rows {
		for c := range k.rows[r] {
			if k.rows[r][c].Style == StyleSuccess {
				if used < maxAccents {
					used++
				} else {
					k.rows[r][c].Style = StyleDefault
				}
			}
		}
	}
	// Second pass: keep blue primary CTAs only within remaining budget.
	for r := range k.rows {
		for c := range k.rows[r] {
			if k.rows[r][c].Style == StylePrimary {
				if used < maxAccents {
					used++
				} else {
					k.rows[r][c].Style = StyleDefault
				}
			}
		}
	}
	return k
}

func (k *Keyboard) BuildTL() tl.Dynamic {
	tlRows := make([]any, 0, len(k.rows))
	for _, row := range k.rows {
		tlButtons := make([]any, 0, len(row))
		for _, btn := range row {
			tlButtons = append(tlButtons, btn.buildTL())
		}
		tlRows = append(tlRows, tl.Dynamic{
			Name:   "keyboardInlineButtonRow",
			Fields: map[string]any{"buttons": tlButtons},
		})
	}
	flags := int32(0)
	fields := map[string]any{"rows": tlRows}
	if k.forceReply {
		flags |= 1 << 5
		fields["force_reply"] = true
	}
	fields["flags"] = flags
	return tl.Dynamic{
		Name:   "replyInlineMarkup",
		Fields: fields,
	}
}

func (b InlineButton) buildTL() tl.Dynamic {
	flags := int32(0)
	fields := map[string]any{
		"text": b.Text,
		"type": b.Type,
	}
	if b.Style != StyleDefault || b.IconID != 0 {
		styleFlags := int32(0)
		styleFields := map[string]any{}
		switch b.Style {
		case StylePrimary:
			styleFlags |= 1 << 0
			styleFields["bg_primary"] = true
		case StyleDanger:
			styleFlags |= 1 << 1
			styleFields["bg_danger"] = true
		case StyleSuccess:
			styleFlags |= 1 << 2
			styleFields["bg_success"] = true
		}
		if b.IconID != 0 {
			styleFlags |= 1 << 3
			styleFields["icon"] = b.IconID
		}
		styleFields["flags"] = styleFlags
		flags |= 1 << 10
		fields["style"] = tl.Dynamic{Name: "keyboardButtonStyle", Fields: styleFields}
	}
	fields["flags"] = flags
	return tl.Dynamic{Name: "keyboardInlineButton", Fields: fields}
}
