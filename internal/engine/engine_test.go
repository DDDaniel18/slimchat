package engine

import (
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"slimchat/internal/model"
	"slimchat/internal/store"
)

type fakeSink struct {
	mu     sync.Mutex
	events []string
	last   map[string]any
}

func (f *fakeSink) Emit(name string, payload any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, name)
	if f.last == nil {
		f.last = map[string]any{}
	}
	f.last[name] = payload
}

func (f *fakeSink) count(name string) int {
	n := 0
	for _, e := range f.events {
		if e == name {
			n++
		}
	}
	return n
}

func newTestEngine(t *testing.T) (*Engine, *store.Store, *fakeSink) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sink := &fakeSink{}
	return newEngine(st, sink), st, sink
}

func textEvt(id string, ts int64) *events.Message {
	e := evt(alice, alice, &waE2E.Message{Conversation: proto.String("msg " + id)})
	e.Info.ID = id
	e.Info.Timestamp = time.Unix(ts, 0)
	return e
}

func TestIncomingMessageStoredAndEmitted(t *testing.T) {
	e, st, sink := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	msgs, _ := st.MessagesBefore(alice.String(), 0, "", 10)
	if len(msgs) != 1 || sink.count("msg") != 1 || sink.count("chat") != 1 {
		t.Fatalf("msgs=%d events=%v", len(msgs), sink.events)
	}
	if c := sink.last["chat"].(model.Chat); c.Unread != 1 || c.LastPreview != "msg A" {
		t.Fatalf("chat=%+v", c)
	}
}

func TestIncomingWhileHiddenCounts(t *testing.T) {
	e, st, _ := newTestEngine(t)
	for i, id := range []string{"A", "B", "C"} {
		e.handleEvent(textEvt(id, int64(100+i)))
	}
	e.handleEvent(textEvt("C", 102)) // duplicate delivery must not count twice
	chats, _ := st.ListChats(10)
	if len(chats) != 1 || chats[0].Unread != 3 {
		t.Fatalf("chats=%+v", chats)
	}
}

func TestReactionAndProtocolMessagesSkipped(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.handleEvent(evt(alice, alice, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")}}))
	e.handleEvent(evt(alice, alice, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{}}))
	if msgs, _ := st.MessagesBefore(alice.String(), 0, "", 10); len(msgs) != 0 {
		t.Fatalf("stored %d", len(msgs))
	}
}

func TestReceiptRaisesStatus(t *testing.T) {
	e, st, sink := newTestEngine(t)
	out := textEvt("MINE", 100)
	out.Info.IsFromMe = true
	e.handleEvent(out)
	e.handleEvent(&events.Receipt{
		MessageSource: types.MessageSource{Chat: alice, Sender: alice},
		MessageIDs:    []types.MessageID{"MINE"}, Type: types.ReceiptTypeRead,
	})
	msgs, _ := st.MessagesBefore(alice.String(), 0, "", 10)
	if msgs[0].Status != model.StatusRead || sink.count("status") != 1 {
		t.Fatalf("status=%d events=%v", msgs[0].Status, sink.events)
	}
}

func TestReadOnOtherDeviceClearsUnread(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	e.handleEvent(&events.Receipt{
		MessageSource: types.MessageSource{Chat: alice, Sender: alice, IsFromMe: true},
		MessageIDs:    []types.MessageID{"A"}, Type: types.ReceiptTypeReadSelf,
	})
	if chats, _ := st.ListChats(10); chats[0].Unread != 0 {
		t.Fatalf("unread=%d", chats[0].Unread)
	}
}

func TestLoggedOutEmits(t *testing.T) {
	e, _, sink := newTestEngine(t)
	e.handleEvent(&events.LoggedOut{})
	if sink.count("loggedOut") != 1 {
		t.Fatalf("events=%v", sink.events)
	}
}

func TestHistorySyncNoUnreadBump(t *testing.T) {
	e, st, _ := newTestEngine(t)
	hm := &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(alice.String()), ID: proto.String("H1")},
		MessageTimestamp: proto.Uint64(50),
		Message:          &waE2E.Message{Conversation: proto.String("old")},
	}}
	e.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{{
		ID: proto.String(alice.String()), Name: proto.String("Alice"), UnreadCount: proto.Uint32(0),
		Messages: []*waHistorySync.HistorySyncMsg{hm, hm},
	}}}})
	chats, _ := st.ListChats(10)
	msgs, _ := st.MessagesBefore(alice.String(), 0, "", 10)
	if len(chats) != 1 || chats[0].Unread != 0 || chats[0].Name != "Alice" || chats[0].LastTS != 50 || len(msgs) != 1 {
		t.Fatalf("chats=%+v msgs=%d", chats, len(msgs))
	}
}
