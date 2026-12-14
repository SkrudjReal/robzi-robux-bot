package bot

import (
	"context"
	"errors"
	"time"

	"github.com/i-execute/GTG/client"
)

type updateSession interface {
	KeepAlive(context.Context, time.Duration) error
	RunUpdates(context.Context, func(context.Context, *client.ObjectResult) error) error
}

// Stop both sides before releasing the session. A ping failure must reach
// the supervisor even when RunUpdates returns context.Canceled.
func runUpdates(ctx context.Context, session updateSession, handle func(context.Context, *client.ObjectResult) error) error {
	sessCtx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := session.KeepAlive(sessCtx, 40*time.Second); err != nil {
			cancel(err)
		}
	}()
	defer func() {
		cancel(nil)
		<-done
	}()
	err := session.RunUpdates(sessCtx, handle)
	if errors.Is(err, context.Canceled) && sessCtx.Err() != nil {
		return context.Cause(sessCtx)
	}
	return err
}
