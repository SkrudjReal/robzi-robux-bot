package bot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/i-execute/GTG/client"
)

type stubSession struct {
	pingErr, readErr error
	stopped          bool
}

func (s *stubSession) KeepAlive(ctx context.Context, interval time.Duration) error {
	defer func() { s.stopped = true }()
	if s.pingErr != nil {
		return s.pingErr
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *stubSession) RunUpdates(ctx context.Context, _ func(context.Context, *client.ObjectResult) error) error {
	if s.readErr != nil {
		return s.readErr
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestUpdateSessionCause(t *testing.T) {
	pingErr := errors.New("SESSION_REVOKED")
	readErr := errors.New("read error")
	for _, tc := range []struct{ ping, read, want error }{
		{pingErr, nil, pingErr},
		{nil, readErr, readErr},
		{nil, nil, context.Canceled},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		if tc.want == context.Canceled {
			cancel()
		}
		s := &stubSession{pingErr: tc.ping, readErr: tc.read}
		err := runUpdates(ctx, s, nil)
		cancel()
		if !errors.Is(err, tc.want) || !s.stopped {
			t.Fatalf("got %v, want %v, stopped=%v", err, tc.want, s.stopped)
		}
	}
}

func TestRetrySendHandlesTransientReconnectAndStopsOnPermanent(t *testing.T) {
	// 1. Transient MTProto reconnect error succeeds on retry
	calls := 0
	err := retrySend(t.Context(), []time.Duration{time.Millisecond, time.Millisecond}, func() error {
		calls++
		if calls < 2 {
			return errors.New("gtg: client lifecycle failed")
		}
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("expected success on 2nd attempt, got err=%v calls=%d", err, calls)
	}

	// 2. Permanent HTML error does not retry
	calls = 0
	err = retrySend(t.Context(), []time.Duration{time.Millisecond, time.Millisecond}, func() error {
		calls++
		return errors.New("rich: parse html: gtg: invalid HTML message")
	})
	if err == nil || calls != 1 {
		t.Fatalf("expected immediate stop on permanent error, got err=%v calls=%d", err, calls)
	}
}
