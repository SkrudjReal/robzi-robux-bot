package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/segmentio/kafka-go"
)

const (
	defaultQueueSize = 4096
	defaultBatchSize = 64
	defaultFlushTick = 25 * time.Millisecond
)

// KafkaPublisher publishes AuditEvents asynchronously via a non-blocking
// bounded batch queue so Kafka stalls never add latency to Telegram handlers.
type KafkaPublisher struct {
	writer  *kafka.Writer
	queue   chan kafka.Message
	dropped atomic.Int64
	closed  atomic.Bool
	wg      sync.WaitGroup
}

func NewKafka(brokers []string, topic, clientID string) (*KafkaPublisher, error) {
	if len(brokers) == 0 || topic == "" {
		return nil, fmt.Errorf("broker: kafka requires brokers and topic")
	}
	w := &kafka.Writer{
		Addr:                   kafka.TCP(brokers...),
		Topic:                  topic,
		Balancer:               &kafka.Hash{},
		BatchSize:              defaultBatchSize,
		BatchTimeout:           defaultFlushTick,
		RequiredAcks:           kafka.RequireOne,
		AllowAutoTopicCreation: true,
		Transport:              &kafka.Transport{ClientID: clientID},
	}
	k := &KafkaPublisher{
		writer: w,
		queue:  make(chan kafka.Message, defaultQueueSize),
	}
	k.wg.Add(1)
	go k.loop()
	return k, nil
}

func (k *KafkaPublisher) Publish(_ context.Context, event domain.AuditEvent) error {
	if k.closed.Load() {
		return nil
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	var keyBuf [32]byte
	var key []byte
	if event.ChatID != 0 {
		key = strconv.AppendInt(keyBuf[:0], event.ChatID, 10)
	} else if event.UserID != 0 {
		key = strconv.AppendInt(keyBuf[:0], event.UserID, 10)
	} else {
		key = []byte(event.Type)
	}
	msg := kafka.Message{
		Key:     append([]byte(nil), key...),
		Value:   payload,
		Time:    event.Timestamp,
		Headers: []kafka.Header{{Key: "event_type", Value: []byte(event.Type)}},
	}
	select {
	case k.queue <- msg:
	default:
		k.dropped.Add(1)
	}
	return nil
}

func (k *KafkaPublisher) Dropped() int64 {
	return k.dropped.Load()
}

func (k *KafkaPublisher) loop() {
	defer k.wg.Done()
	batch := make([]kafka.Message, 0, defaultBatchSize)
	ticker := time.NewTicker(defaultFlushTick)
	defer ticker.Stop()

	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = k.writer.WriteMessages(ctx, batch...)
		cancel()
		clear(batch)
		batch = batch[:0]
	}

	for {
		select {
		case msg, ok := <-k.queue:
			if !ok {
				flush()
				return
			}
			batch = append(batch, msg)
			if len(batch) >= defaultBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (k *KafkaPublisher) Close() error {
	if k == nil || k.writer == nil {
		return nil
	}
	if k.closed.CompareAndSwap(false, true) {
		close(k.queue)
		k.wg.Wait()
	}
	return k.writer.Close()
}
