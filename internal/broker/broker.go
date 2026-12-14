package broker

import (
	"context"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
)

// Publisher emits domain/lifecycle events (user.started, chat.joined, etc.)
// to an enterprise message bus (Kafka) or a Noop sink in local dev.
type Publisher interface {
	Publish(ctx context.Context, event domain.AuditEvent) error
	Close() error
}

// NoopPublisher discards events when BROKER_DRIVER=noop.
type NoopPublisher struct{}

func (NoopPublisher) Publish(context.Context, domain.AuditEvent) error { return nil }
func (NoopPublisher) Close() error                                     { return nil }
