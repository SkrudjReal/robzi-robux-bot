package bot

import (
	"context"
	"encoding/json"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/i-execute/GTG/tl"
)

// handleWidgetQuery responds to Bot API 10.4 interactive Widget queries
// (updateBotWidgetQuery#b373fe68 -> messages.setBotWidgetQueryAnswer#f8cdec6a),
// supporting Data, TON SignData, and TON SentTransaction query types.
func (e *Engine) handleWidgetQuery(ctx context.Context, ev *middleware.Event) error {
	queryType := ""
	if qt, ok := ev.Raw.Fields["query_type"].(tl.Dynamic); ok {
		queryType = qt.Name
	}

	_ = e.broker.Publish(ctx, domain.AuditEvent{
		Type:      "widget.queried",
		UserID:    ev.UserID,
		ChatID:    ev.ChatID,
		Payload:   map[string]any{"query_type": queryType, "data": ev.Data},
		Timestamp: time.Now().UTC(),
	})

	resp := map[string]any{
		"ok":         true,
		"query_type": queryType,
		"echo":       ev.Data,
		"ts":         time.Now().UTC().Unix(),
	}
	encoded, _ := json.Marshal(resp)

	_, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "messages.setBotWidgetQueryAnswer",
		Fields: map[string]any{
			"flags":    int32(1 << 0),
			"query_id": ev.QueryID,
			"result":   string(encoded),
		},
	})
	return err
}
