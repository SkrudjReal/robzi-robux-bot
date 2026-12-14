package rich

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/i-execute/GTG/tl"
)

// CustomEmoji binds a Telegram custom_emoji document_id to its Unicode fallback.
type CustomEmoji struct {
	ID       int64
	Fallback string
}

func (e CustomEmoji) HTML() string {
	return fmt.Sprintf(`<tg-emoji emoji-id="%d">%s</tg-emoji>`, e.ID, e.Fallback)
}

func (e CustomEmoji) MTProtoHTML() string {
	return fmt.Sprintf(`<a href="tg://emoji?id=%d">%s</a>`, e.ID, e.Fallback)
}

func (e CustomEmoji) RichText() tl.Dynamic {
	return tl.Dynamic{
		Name: "textCustomEmoji",
		Fields: map[string]any{
			"document_id": e.ID,
			"alt":         e.Fallback,
		},
	}
}

// DefaultIcons provides a cohesive, minimalist white adaptive Telegram iOS icon
// palette (all verified from `tgiosicons` with `text_color: true` so icons adapt
// cleanly to both dark and light Telegram themes). For domain-specific icons,
// use PickWhite("оплата") or PickSemantic("ton", "Crypto_Emoji").
var DefaultIcons = struct {
	Sparkle  CustomEmoji
	Rocket   CustomEmoji
	Telegram CustomEmoji
	Shield   CustomEmoji
	Terminal CustomEmoji
	Command  CustomEmoji
	WebApp   CustomEmoji
	Link     CustomEmoji
	Search   CustomEmoji
	Group    CustomEmoji
	User     CustomEmoji
	Check    CustomEmoji
	Warning  CustomEmoji
	Close    CustomEmoji
	Delete   CustomEmoji
	Settings CustomEmoji
	Refresh  CustomEmoji
	Back     CustomEmoji
	Wallet   CustomEmoji
	TON      CustomEmoji
	Gift     CustomEmoji
	List     CustomEmoji
	Copy     CustomEmoji
	Edit     CustomEmoji
	Info     CustomEmoji
	Help     CustomEmoji
	Bot      CustomEmoji
	Chat     CustomEmoji
	Lock     CustomEmoji
	Home     CustomEmoji
	Download CustomEmoji
	Folder   CustomEmoji
}{
	Sparkle:  CustomEmoji{ID: 6028338546736107668, Fallback: "⭐️"},
	Rocket:   CustomEmoji{ID: 5920515922505765329, Fallback: "⚡️"},
	Telegram: CustomEmoji{ID: 6028346797368283073, Fallback: "✈️"},
	Shield:   CustomEmoji{ID: 6030445631921721471, Fallback: "🛡️"},
	Terminal: CustomEmoji{ID: 5940433880585605708, Fallback: "⚡"},
	Command:  CustomEmoji{ID: 5962952497197748583, Fallback: "⌘"},
	WebApp:   CustomEmoji{ID: 6034834092065821141, Fallback: "🪟"},
	Link:     CustomEmoji{ID: 6028171274939797252, Fallback: "🔗"},
	Search:   CustomEmoji{ID: 6032850693348399258, Fallback: "🔎"},
	Group:    CustomEmoji{ID: 6033125983572201397, Fallback: "👥"},
	User:     CustomEmoji{ID: 6035084557378654059, Fallback: "👤"},
	Check:    CustomEmoji{ID: 5774022692642492953, Fallback: "✅"},
	Warning:  CustomEmoji{ID: 6030563507299160824, Fallback: "⚠️"},
	Close:    CustomEmoji{ID: 5774077015388852135, Fallback: "❌"},
	Delete:   CustomEmoji{ID: 6039522349517115015, Fallback: "🗑"},
	Settings: CustomEmoji{ID: 6032742198179532882, Fallback: "⚙️"},
	Refresh:  CustomEmoji{ID: 6030657343744644592, Fallback: "🔁"},
	Back:     CustomEmoji{ID: 5960671702059848143, Fallback: "⬅️"},
	Wallet:   CustomEmoji{ID: 5904462880941545555, Fallback: "🪙"},
	TON:      CustomEmoji{ID: 5778421276024509124, Fallback: "💰"},
	Gift:     CustomEmoji{ID: 5773677501825945508, Fallback: "🎁"},
	List:     CustomEmoji{ID: 5766994197705921104, Fallback: "🗂"},
	Copy:     CustomEmoji{ID: 6034969813032374911, Fallback: "📄"},
	Edit:     CustomEmoji{ID: 6039779802741739617, Fallback: "✏️"},
	Info:     CustomEmoji{ID: 6028435952299413210, Fallback: "ℹ️"},
	Help:     CustomEmoji{ID: 6030848053177486888, Fallback: "❓"},
	Bot:      CustomEmoji{ID: 6030400221232501136, Fallback: "🤖"},
	Chat:     CustomEmoji{ID: 6037421444789440735, Fallback: "💬"},
	Lock:     CustomEmoji{ID: 6037249452824072506, Fallback: "🔒"},
	Home:     CustomEmoji{ID: 6042137469204303531, Fallback: "🏠"},
	Download: CustomEmoji{ID: 6037157012242960559, Fallback: "⬇️"},
	Folder:   CustomEmoji{ID: 5805550320985578625, Fallback: "📁"},
}

// NormalizeTGEmoji rewrites <tg-emoji emoji-id="...">x</tg-emoji> into
// <a href="tg://emoji?id=...">x</a> in a single zero-regex scan.
// Returns source untouched with zero allocations when no <tg-emoji tag is present.
func NormalizeTGEmoji(source string) string {
	const openTag = "<tg-emoji"
	const closeTag = "</tg-emoji>"
	first := strings.Index(source, openTag)
	if first < 0 {
		return source
	}
	var out strings.Builder
	out.Grow(len(source) + 16)
	pos := 0
	for {
		idx := strings.Index(source[pos:], openTag)
		if idx < 0 {
			out.WriteString(source[pos:])
			break
		}
		idx += pos
		out.WriteString(source[pos:idx])

		gt := strings.IndexByte(source[idx:], '>')
		if gt < 0 {
			out.WriteString(source[idx:])
			break
		}
		gt += idx
		end := strings.Index(source[gt+1:], closeTag)
		if end < 0 {
			out.WriteString(source[idx:])
			break
		}
		end += gt + 1

		id, ok := extractEmojiID(source[idx+len(openTag) : gt])
		if !ok {
			out.WriteString(source[idx : end+len(closeTag)])
		} else {
			out.WriteString(`<a href="tg://emoji?id=`)
			out.WriteString(id)
			out.WriteString(`">`)
			out.WriteString(source[gt+1 : end])
			out.WriteString(`</a>`)
		}
		pos = end + len(closeTag)
	}
	return out.String()
}

func extractEmojiID(attrs string) (string, bool) {
	const key = "emoji-id="
	i := strings.Index(attrs, key)
	if i < 0 {
		return "", false
	}
	s := attrs[i+len(key):]
	if len(s) < 3 || (s[0] != '"' && s[0] != '\'') {
		return "", false
	}
	q := s[0]
	end := strings.IndexByte(s[1:], q)
	if end <= 0 {
		return "", false
	}
	id := s[1 : 1+end]
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return "", false
	}
	return id, true
}
