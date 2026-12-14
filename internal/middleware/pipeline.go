package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
	"github.com/i-execute/GTG/tl"
)

type EventKind string

const (
	KindMessage     EventKind = "message"
	KindCallback    EventKind = "callback"
	KindInlineQuery EventKind = "inline_query"
	KindChatMember  EventKind = "chat_member"
	KindWidgetQuery EventKind = "widget_query"
	KindGuestQuery  EventKind = "guest_query"
	KindJoinRequest EventKind = "join_request"
	KindPrecheckout EventKind = "precheckout"
	KindRawUpdate   EventKind = "raw"
)

type Event struct {
	Kind      EventKind
	UserID    int64
	ChatID    int64
	MessageID int32
	QueryID   int64
	Text      string
	Data      string
	Raw       tl.Dynamic
}

type HandlerFunc func(ctx context.Context, ev *Event) error
type Middleware func(next HandlerFunc) HandlerFunc

func Chain(h HandlerFunc, mws ...Middleware) HandlerFunc {
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

func Recover(log *slog.Logger, metrics *observability.Metrics) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, ev *Event) (err error) {
			defer func() {
				if rec := recover(); rec != nil {
					if metrics != nil {
						metrics.ErrorsTotal.WithLabelValues("panic").Inc()
					}
					if log != nil {
						log.Error("handler panic recovered", "kind", ev.Kind, "user_id", ev.UserID, "panic", rec)
					}
					err = fmt.Errorf("handler panic: %v", rec)
				}
			}()
			return next(ctx, ev)
		}
	}
}

func Observe(log *slog.Logger, metrics *observability.Metrics) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, ev *Event) error {
			start := time.Now()
			if metrics != nil {
				metrics.UpdatesTotal.WithLabelValues(string(ev.Kind)).Inc()
			}
			err := next(ctx, ev)
			dur := time.Since(start)
			if metrics != nil {
				metrics.HandlerDuration.WithLabelValues(string(ev.Kind)).Observe(dur.Seconds())
				if err != nil {
					metrics.ErrorsTotal.WithLabelValues(string(ev.Kind)).Inc()
				}
			}
			if log != nil && err != nil {
				log.Error("update failed", "kind", ev.Kind, "user_id", ev.UserID, "chat_id", ev.ChatID, "dur", dur, "err", err)
			}
			return err
		}
	}
}

const lockStripes = 4096

// PerUserSerializer enforces per-user update ordering using a fixed 4096-stripe
// mutex table: O(1) bounded memory forever, zero allocations per update, zero GC pressure.
type PerUserSerializer struct {
	stripes [lockStripes]sync.Mutex
}

func NewPerUserSerializer() *PerUserSerializer {
	return &PerUserSerializer{}
}

func (s *PerUserSerializer) Middleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, ev *Event) error {
			if ev.UserID == 0 || ev.Kind == KindChatMember {
				return next(ctx, ev)
			}
			idx := (uint64(ev.UserID) * 0x9e3779b97f4a7c15) >> 52
			mu := &s.stripes[idx&(lockStripes-1)]
			mu.Lock()
			defer mu.Unlock()
			return next(ctx, ev)
		}
	}
}
