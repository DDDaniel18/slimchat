package engine

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var (
	alice = types.NewJID("972500000001", types.DefaultUserServer)
	bob   = types.NewJID("972500000002", types.DefaultUserServer)
	group = types.NewJID("120363000000000001", types.GroupServer)
)

func evt(chat, sender types.JID, m *waE2E.Message) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: chat.Server == types.GroupServer},
			ID:            "M1", PushName: "Alice", Timestamp: time.Unix(1700000000, 0),
		},
		Message: m,
	}
}

func TestConvertPlainText(t *testing.T) {
	m := FromMessageEvent(evt(alice, alice, &waE2E.Message{Conversation: proto.String("שלום")}))
	if m.Kind != "text" || m.Text != "שלום" || m.ChatJID != alice.String() || m.ID != "M1" || m.TS != 1700000000 {
		t.Fatalf("got %+v", m)
	}
}

func TestConvertExtendedTextWithQuote(t *testing.T) {
	m := FromMessageEvent(evt(alice, alice, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String("reply"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("Q1"), IsForwarded: proto.Bool(true)},
	}}))
	if m.Kind != "text" || m.Text != "reply" || m.QuotedID != "Q1" || !m.Forwarded {
		t.Fatalf("got %+v", m)
	}
}

func TestConvertUnsupportedKinds(t *testing.T) {
	cases := map[string]*waE2E.Message{
		"[sticker]": {StickerMessage: &waE2E.StickerMessage{}},
		"[poll]":    {PollCreationMessage: &waE2E.PollCreationMessage{}},
		"[photo]":   {ImageMessage: &waE2E.ImageMessage{}},
		"[message]": {},
	}
	for want, msg := range cases {
		m := FromMessageEvent(evt(alice, alice, msg))
		if m.Kind != "unsupported" || m.Text != want {
			t.Errorf("%s: got kind=%q text=%q", want, m.Kind, m.Text)
		}
	}
}

func TestConvertFromMeAndGroupSender(t *testing.T) {
	e := evt(group, bob, &waE2E.Message{Conversation: proto.String("hi")})
	m := FromMessageEvent(e)
	if m.ChatJID != group.String() || m.SenderJID != bob.String() || m.FromMe || m.SenderName != "Alice" {
		t.Fatalf("got %+v", m)
	}
	e.Info.IsFromMe = true
	if !FromMessageEvent(e).FromMe {
		t.Fatal("FromMe not set")
	}
}

func TestHistoryConversation(t *testing.T) {
	web := func(id string, fromMe bool) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{RemoteJID: proto.String(alice.String()), FromMe: proto.Bool(fromMe), ID: proto.String(id)},
			MessageTimestamp: proto.Uint64(1700000000),
			Message:          &waE2E.Message{Conversation: proto.String("old " + id)},
		}}
	}
	conv := &waHistorySync.Conversation{ID: proto.String(alice.String()), Messages: []*waHistorySync.HistorySyncMsg{web("H1", false), web("H2", true)}}
	got := FromHistory(conv)
	if len(got) != 2 || got[0].ChatJID != alice.String() || got[0].Text != "old H1" || got[0].SenderJID != alice.String() || !got[1].FromMe {
		t.Fatalf("got %+v", got)
	}
}
