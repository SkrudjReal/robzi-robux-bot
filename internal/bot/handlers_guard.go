package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/ai"
	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/i-execute/GTG/tl"
)

// handleJoinRequest handles Bot API 10.1 Guard Bot join request queries
// (updateBotChatInviteRequester#7cb34d79 -> bots.setJoinChatResults#e71a4810).
// When AI DecisionClient is configured, evaluates the requester bio/about with
// calibrated judgment; otherwise challenges via WebView or approves cleanly.
func (e *Engine) handleJoinRequest(ctx context.Context, ev *middleware.Event) error {
	if ev.QueryID == 0 {
		return nil
	}
	about, _ := ev.Raw.Fields["about"].(string)

	result := tl.Dynamic{Name: "joinChatBotResultApproved", Fields: map[string]any{}}
	verdict := "approved"

	if e.decider != nil && e.decider.Enabled() {
		ans, err := e.decider.Ask(ctx, "join_guard", fmt.Sprintf("user_id=%d about=%q", ev.UserID, about), []ai.Question{
			{
				Type:         "choice",
				Name:         "action",
				Instructions: "Decide whether to approve, decline, or challenge this group join request.",
				Choices: []ai.ChoiceOption{
					{Value: "approve", Description: "Legitimate human user"},
					{Value: "challenge", Description: "Uncertain, verify via Mini App"},
					{Value: "decline", Description: "Clear spam or bot"},
				},
			},
		})
		if err == nil {
			switch ans["action"].Choice {
			case "decline":
				result = tl.Dynamic{Name: "joinChatBotResultDeclined", Fields: map[string]any{}}
				verdict = "declined"
			case "challenge":
				result = tl.Dynamic{
					Name:   "joinChatBotResultWebView",
					Fields: map[string]any{"url": e.cfg.WebAppPublicURL},
				}
				verdict = "webview"
			}
		}
	}

	_ = e.broker.Publish(ctx, domain.AuditEvent{
		Type:      "chat.join_request",
		UserID:    ev.UserID,
		ChatID:    ev.ChatID,
		Payload:   map[string]any{"verdict": verdict},
		Timestamp: time.Now().UTC(),
	})

	_, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "bots.setJoinChatResults",
		Fields: map[string]any{
			"query_id": ev.QueryID,
			"result":   result,
		},
	})
	return err
}
