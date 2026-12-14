package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/i-execute/GTG/tl"
)

// StreamRichDraft pushes a live Bot API 10.1/10.3 RichMessage draft update
// (messages.setTyping + inputSendMessageRichMessageDraftAction#a937c7be) with
// optional Stop button support (can_stop, keep_on_stop).
func (e *Engine) StreamRichDraft(ctx context.Context, chatID int64, topMsgID int32, draftID int64, canStop, keepOnStop bool, rm *rich.Message) error {
	peer, ok := e.entities.PeerByID(chatID)
	if !ok {
		return fmt.Errorf("bot: unknown peer %d", chatID)
	}
	actionFlags := int32(0)
	actionFields := map[string]any{
		"random_id":    draftID,
		"rich_message": rm.BuildTL(),
	}
	if canStop {
		actionFlags |= 1 << 0
		actionFields["can_stop"] = true
	}
	if keepOnStop {
		actionFlags |= 1 << 1
		actionFields["keep_on_stop"] = true
	}
	actionFields["flags"] = actionFlags

	typingFlags := int32(0)
	typingFields := map[string]any{
		"peer":   peer,
		"action": tl.Dynamic{Name: "inputSendMessageRichMessageDraftAction", Fields: actionFields},
	}
	if topMsgID > 0 {
		typingFlags |= 1 << 0
		typingFields["top_msg_id"] = topMsgID
	}
	typingFields["flags"] = typingFlags
	_, err := e.managed.Call(ctx, tl.Dynamic{Name: "messages.setTyping", Fields: typingFields})
	return err
}

// StreamAIResponse consumes a token channel (from Codex / AGY / Gemini),
// throttles RichMessage draft frames (with a pageBlockThinking reasoning block)
// every ~300ms, and sends the finalized RichMessage once streaming finishes.
func (e *Engine) StreamAIResponse(ctx context.Context, chatID int64, topMsgID int32, title string, tokens <-chan string, kb *rich.Keyboard) (string, error) {
	draftID := randomInt64()
	var buf strings.Builder
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	dirty := false
	flushDraft := func() {
		if !dirty || buf.Len() == 0 {
			return
		}
		dirty = false
		rm := rich.NewMessage().
			Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" "+title)).
			Thinking(rich.Plain("Streaming live response via Layer 236 RichMessage draft...")).
			Paragraph(rich.Plain(buf.String()))
		_ = e.StreamRichDraft(ctx, chatID, topMsgID, draftID, true, true, rm)
	}

	for {
		select {
		case <-ctx.Done():
			goto finalize
		case tok, ok := <-tokens:
			if !ok {
				goto finalize
			}
			buf.WriteString(tok)
			dirty = true
		case <-ticker.C:
			flushDraft()
		}
	}

finalize:
	finalText := strings.TrimSpace(buf.String())
	if finalText == "" {
		finalText = "(empty response)"
	}
	finalRM := rich.NewMessage().
		Title(rich.Emoji(rich.DefaultIcons.Sparkle), rich.Plain(" "+title)).
		Paragraph(rich.Plain(finalText)).
		FallbackHTML(fmt.Sprintf("%s <b>%s</b>\n\n%s", rich.DefaultIcons.Sparkle.HTML(), title, finalText))
	return finalText, e.SendRichMessage(ctx, chatID, finalRM, kb)
}
