package middleware_test

import (
	"context"
	"testing"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
)

func TestThrottleAllowsBurstBlocksSpamAndExemptsAdmins(t *testing.T) {
	store := cache.NewMemory(100)
	var called, throttled int

	h := middleware.Chain(
		func(ctx context.Context, ev *middleware.Event) error {
			called++
			return nil
		},
		middleware.Throttle(middleware.ThrottleOptions{
			Store:  store,
			Window: 150 * time.Millisecond,
			Burst:  2,
			IsAdmin: func(uid int64) bool {
				return uid == 777
			},
			OnThrottled: func(context.Context, *middleware.Event, time.Duration) {
				throttled++
			},
		}),
	)

	userEv := &middleware.Event{Kind: middleware.KindMessage, UserID: 1001}
	for i := 0; i < 4; i++ {
		if err := h(context.Background(), userEv); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
	}
	if called != 2 || throttled != 2 {
		t.Fatalf("want called=2 throttled=2, got called=%d throttled=%d", called, throttled)
	}

	adminEv := &middleware.Event{Kind: middleware.KindMessage, UserID: 777}
	for i := 0; i < 5; i++ {
		_ = h(context.Background(), adminEv)
	}
	if called != 7 {
		t.Fatalf("admin should bypass throttle, got called=%d", called)
	}

	time.Sleep(180 * time.Millisecond)
	_ = h(context.Background(), userEv)
	if called != 8 {
		t.Fatalf("user should pass after window reset, got called=%d", called)
	}
}

func BenchmarkHotPathThrottleAndStripedLock(b *testing.B) {
	store := cache.NewMemory(65536)
	ser := middleware.NewPerUserSerializer()
	h := middleware.Chain(
		func(context.Context, *middleware.Event) error { return nil },
		middleware.Throttle(middleware.ThrottleOptions{
			Store:  store,
			Window: time.Second,
			Burst:  1_000_000,
		}),
		ser.Middleware(),
	)
	ctx := context.Background()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		ev := &middleware.Event{Kind: middleware.KindMessage, UserID: 42}
		var i int64
		for pb.Next() {
			i++
			ev.UserID = (i & 1023) + 1
			_ = h(ctx, ev)
		}
	})
}
