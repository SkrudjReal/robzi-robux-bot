package middleware

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
)

type ThrottleOptions struct {
	Store       cache.Store
	Window      time.Duration
	Burst       int
	IsAdmin     func(userID int64) bool
	OnThrottled func(ctx context.Context, ev *Event, retryAfter time.Duration)
	Logger      *slog.Logger
	Metrics     *observability.Metrics
}

// Throttle enforces per-user rate limits using a stack-formatted key buffer
// (avoiding fmt.Sprintf allocations on every update).
func Throttle(opts ThrottleOptions) Middleware {
	if opts.Window <= 0 {
		opts.Window = 1500 * time.Millisecond
	}
	if opts.Burst <= 0 {
		opts.Burst = 3
	}
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, ev *Event) error {
			if opts.Store == nil || ev.UserID == 0 || ev.Kind == KindChatMember {
				return next(ctx, ev)
			}
			if opts.IsAdmin != nil && opts.IsAdmin(ev.UserID) {
				return next(ctx, ev)
			}

			var keyBuf [48]byte
			b := append(keyBuf[:0], "th:"...)
			b = append(b, ev.Kind...)
			b = append(b, ':')
			b = strconv.AppendInt(b, ev.UserID, 10)

			allowed, _, retryAfter, err := cache.AllowRateBytes(ctx, opts.Store, b, opts.Burst, opts.Window)
			if err != nil {
				if opts.Logger != nil {
					opts.Logger.Warn("throttle store error, failing open", "err", err)
				}
				return next(ctx, ev)
			}
			if !allowed {
				if opts.Metrics != nil {
					opts.Metrics.ThrottledTotal.WithLabelValues(string(ev.Kind)).Inc()
				}
				if opts.OnThrottled != nil {
					opts.OnThrottled(ctx, ev, retryAfter)
				}
				return nil
			}
			return next(ctx, ev)
		}
	}
}
