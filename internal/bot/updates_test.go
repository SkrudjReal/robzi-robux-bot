package bot

import (
	"errors"
	"testing"

	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/i-execute/GTG/entities"
	"github.com/i-execute/GTG/schema"
	"github.com/i-execute/GTG/tl"
	"github.com/i-execute/GTG/tlpack"
)

func updateFixture(t testing.TB, messages, noise, peers int) (*tlpack.Object, []byte) {
	t.Helper()
	var updates, users []any
	for i := range noise {
		updates = append(updates, tl.Dynamic{Name: "updateUserStatus", Fields: map[string]any{"user_id": int64(i + 1), "status": tl.Dynamic{Name: "userStatusEmpty"}}})
	}
	for i := range messages {
		msg := tl.Dynamic{Name: "message", Fields: map[string]any{"id": int32(i + 1), "date": int32(1), "peer_id": tl.Dynamic{Name: "peerUser", Fields: map[string]any{"user_id": int64(7)}}, "message": "/help"}}
		updates = append(updates, tl.Dynamic{Name: "updateNewMessage", Fields: map[string]any{"message": msg, "pts": int32(i + 1), "pts_count": int32(1)}})
	}
	for i := range peers {
		users = append(users, tl.Dynamic{Name: "user", Fields: map[string]any{"id": int64(i + 1), "first_name": "Demo", "username": "fixture"}})
	}
	r := schema.BuiltinRegistry()
	o, err := tlpack.DynamicToObject(r, tl.Dynamic{Name: "updates", Fields: map[string]any{"updates": updates, "users": users, "chats": []any{}, "date": int32(1), "seq": int32(1)}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := tlpack.Encode(o)
	if err != nil {
		t.Fatal(err)
	}
	obj, _, err := tlpack.DecodeWith(r, wire, tlpack.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return obj, wire
}

func BenchmarkExtract(b *testing.B) {
	for _, tc := range []struct {
		name                   string
		messages, noise, peers int
	}{{"Single", 1, 0, 1}, {"Mixed", 2, 12, 16}, {"Noise", 0, 12, 16}} {
		b.Run(tc.name, func(b *testing.B) {
			obj, _ := updateFixture(b, tc.messages, tc.noise, tc.peers)
			target := new(Engine)
			b.ReportAllocs()
			for b.Loop() {
				n := 0
				err := target.visitUpdates(obj, func(ev *middleware.Event) error {
					if ev.Text != "/help" {
						b.Fatal("bad message")
					}
					n++
					return nil
				})
				if err != nil {
					b.Fatal(err)
				}
				if n != tc.messages {
					b.Fatal(n)
				}
			}
		})
	}
}

func TestVisitUpdates(t *testing.T) {
	target := new(Engine)
	obj, wire := updateFixture(t, 2, 12, 16)
	calls := 0
	stop := errors.New("stop")
	err := target.visitUpdates(obj, func(ev *middleware.Event) error { calls++; return stop })
	if err != stop || calls != 1 {
		t.Fatal("did not stop after the first event", calls, err)
	}
	var events []*middleware.Event
	err = target.visitUpdates(obj, func(ev *middleware.Event) error { events = append(events, ev); return nil })
	clear(wire)
	if err != nil || len(events) != 2 {
		t.Fatal(len(events), err)
	}
	for i, ev := range events {
		if ev.MessageID != int32(i+1) || ev.ChatID != 7 || ev.UserID != 7 || ev.Text != "/help" || ev.Raw.Name != "message" || ev.Raw.Fields["message"] != "/help" {
			t.Fatal("lost order or retained wire", ev)
		}
	}
}

func TestIgnoreOutgoingShortMessages(t *testing.T) {
	for _, name := range []string{"updateShortMessage", "updateShortChatMessage"} {
		fields := map[string]any{"out": true, "id": int32(1), "message": "/start", "date": int32(1), "pts": int32(2), "pts_count": int32(1)}
		if name == "updateShortMessage" {
			fields["user_id"] = int64(1)
		} else {
			fields["chat_id"] = int64(1)
			fields["from_id"] = int64(2)
		}
		if new(Engine).extractEvent(testObject(t, tl.Dynamic{Name: name, Fields: fields})) != nil {
			t.Fatal(name)
		}
	}
}

func testObject(t *testing.T, dyn tl.Dynamic) *tlpack.Object {
	t.Helper()
	obj, err := tlpack.DynamicToObject(schema.BuiltinRegistry(), dyn)
	if err != nil {
		t.Fatal(err)
	}
	return obj
}

func TestUpdateContainers(t *testing.T) {
	messages, _ := updateFixture(t, 1, 0, 0)
	fields := tlpack.ObjectToDynamic(messages).Fields
	item := fields["updates"].([]any)[0]
	fields["seq_start"] = int32(1)
	for _, dyn := range []tl.Dynamic{
		{Name: "updatesCombined", Fields: fields},
		{Name: "updateShort", Fields: map[string]any{"update": item, "date": int32(1)}},
		item.(tl.Dynamic),
	} {
		n := 0
		err := new(Engine).visitUpdates(testObject(t, dyn), func(ev *middleware.Event) error {
			n++
			if ev.Text != "/help" {
				t.Fatal(ev)
			}
			return nil
		})
		if err != nil || n != 1 {
			t.Fatal(dyn.Name, n, err)
		}
	}
}

func BenchmarkPipeline(b *testing.B) {
	_, wire := updateFixture(b, 2, 12, 16)
	r := schema.BuiltinRegistry()
	target := new(Engine)
	target.entities = entities.New()
	b.ReportAllocs()
	for b.Loop() {
		obj, _, err := tlpack.DecodeWith(r, wire, tlpack.DefaultLimits())
		if err != nil {
			b.Fatal(err)
		}
		if err := target.entities.IngestObject(obj); err != nil {
			b.Fatal(err)
		}
		target.ingestUsersFromObject(obj)
		target.ingestChatsFromObject(obj)
		n := 0
		err = target.visitUpdates(obj, func(ev *middleware.Event) error {
			if ev.Text == "/help" {
				n++
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
		if n != 2 {
			b.Fatal(n)
		}
	}
}
