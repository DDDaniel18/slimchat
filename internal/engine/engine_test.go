package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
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

// Review #1: "chat" must reach the UI before "msg", so the open chat's
// mark-read logic sees the new unread count.
func TestChatEmittedBeforeMsg(t *testing.T) {
	e, _, sink := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	ci, mi := -1, -1
	for i, n := range sink.events {
		if n == "chat" && ci < 0 {
			ci = i
		}
		if n == "msg" && mi < 0 {
			mi = i
		}
	}
	if ci < 0 || mi < 0 || ci > mi {
		t.Fatalf("events=%v", sink.events)
	}
}

// Review #3: a pending message left behind (crash/quit mid-send) is marked
// failed at startup instead of spinning forever.
func TestFailedSendMarked(t *testing.T) {
	e, st, sink := newTestEngine(t)
	st.UpsertMessage(model.Message{ID: "P", ChatJID: alice.String(), FromMe: true, TS: 1, Kind: "text", Text: "x"})
	e.markFailed(alice.String(), "P")
	m, _ := st.Message(alice.String(), "P")
	if m.Status != model.StatusFailed || sink.count("status") != 1 {
		t.Fatalf("status=%d events=%v", m.Status, sink.events)
	}
}

// Review #4: status updates and broadcast lists are not chats.
func TestBroadcastIgnored(t *testing.T) {
	e, st, _ := newTestEngine(t)
	ev := evt(types.StatusBroadcastJID, alice, &waE2E.Message{Conversation: proto.String("my status")})
	ev.Info.IsGroup = true
	e.handleEvent(ev)
	e.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{{
		ID: proto.String(types.StatusBroadcastJID.String()),
	}}}})
	if chats, _ := st.ListChats(10); len(chats) != 0 {
		t.Fatalf("chats=%+v", chats)
	}
	if _, err := e.SendText(context.Background(), types.StatusBroadcastJID.String(), "hi", ""); !errors.Is(err, ErrBroadcast) {
		t.Fatalf("send to status: err=%v", err)
	}
}

// Review #5: history messages arrive wrapped (disappearing chats, view once).
func TestHistoryUnwrapsEphemeral(t *testing.T) {
	conv := &waHistorySync.Conversation{ID: proto.String(alice.String()), Messages: []*waHistorySync.HistorySyncMsg{{
		Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{RemoteJID: proto.String(alice.String()), ID: proto.String("E1")},
			MessageTimestamp: proto.Uint64(1),
			Message: &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{Conversation: proto.String("secret")},
			}},
		},
	}}}
	got := FromHistory(conv)
	if len(got) != 1 || got[0].Text != "secret" || got[0].Kind != "text" {
		t.Fatalf("got %+v", got)
	}
}

// Review #6: a phone number is never stored as a name (the UI shows it as a
// fallback), so a real name can fill in later; push name updates fill it.
func TestNoPhoneNumberAsName(t *testing.T) {
	e, st, sink := newTestEngine(t)
	ev := textEvt("A", 100)
	ev.Info.PushName = ""
	e.handleEvent(ev)
	if c, _ := st.Chat(alice.String()); c.Name != "" {
		t.Fatalf("name=%q", c.Name)
	}
	e.handleEvent(&events.PushName{JID: alice, NewPushName: "Alice"})
	if c, _ := st.Chat(alice.String()); c.Name != "Alice" {
		t.Fatalf("after push name: %q", c.Name)
	}
	if sink.count("chat") < 2 {
		t.Fatalf("events=%v", sink.events)
	}
}

// Review minor #1 (re-graded): a linked device announces "paired" when it
// connects, so a page that asked too early still leaves the QR screen.
func TestAnnounceLinked(t *testing.T) {
	e, _, sink := newTestEngine(t)
	e.announce(true)
	e.announce(false)
	if sink.count("paired") != 1 {
		t.Fatalf("events=%v", sink.events)
	}
}

// User report: archived chats must not show. Live archive actions from the
// phone set/clear the flag.
func TestArchiveEvent(t *testing.T) {
	e, st, sink := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	e.handleEvent(&events.Archive{JID: alice, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(true)}})
	if c, _ := st.Chat(alice.String()); !c.Archived {
		t.Fatal("not archived")
	}
	e.handleEvent(&events.Archive{JID: alice, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(false)}})
	if c, _ := st.Chat(alice.String()); c.Archived {
		t.Fatal("still archived")
	}
	if sink.count("chat") < 3 {
		t.Fatalf("events=%v", sink.events)
	}
}

// After app-state sync, every chat takes its archived, pinned and muted
// state from the phone's chat settings.
func TestSyncSettings(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	st.BumpChat(bob.String(), 50, "x", false)
	future := time.Now().Add(time.Hour)
	e.syncSettings(func(jid string) (types.LocalChatSettings, bool) {
		if jid == alice.String() {
			return types.LocalChatSettings{Found: true, Archived: true}, true
		}
		return types.LocalChatSettings{Found: true, Pinned: true, MutedUntil: future}, true
	})
	a, _ := st.Chat(alice.String())
	b, _ := st.Chat(bob.String())
	if !a.Archived || b.Archived || a.Pinned || !b.Pinned || a.Muted || !b.Muted {
		t.Fatalf("alice=%+v bob=%+v", a, b)
	}
}

func TestPinAndMuteEvents(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	e.handleEvent(&events.Pin{JID: alice, Action: &waSyncAction.PinAction{Pinned: proto.Bool(true)}})
	e.handleEvent(&events.Mute{JID: alice, Action: &waSyncAction.MuteAction{Muted: proto.Bool(true), MuteEndTimestamp: proto.Int64(-1)}})
	c, _ := st.Chat(alice.String())
	if !c.Pinned || !c.Muted {
		t.Fatalf("after pin+mute forever: %+v", c)
	}
	e.handleEvent(&events.Mute{JID: alice, Action: &waSyncAction.MuteAction{Muted: proto.Bool(true), MuteEndTimestamp: proto.Int64(time.Now().Add(-time.Minute).UnixMilli())}})
	if c, _ := st.Chat(alice.String()); c.Muted {
		t.Fatal("a mute that already ended must not count")
	}
}

// New messages from others raise a notification, unless the chat is muted
// or the message is old (the backlog after being offline).
func TestNotifyIncoming(t *testing.T) {
	e, st, _ := newTestEngine(t)
	var got []string
	e.OnIncoming = func(c model.Chat, m model.Message) { got = append(got, m.ID) }
	now := time.Now().Unix()
	e.handleEvent(textEvt("fresh", now))
	e.handleEvent(textEvt("old", now-3600))
	st.SetMuted(alice.String(), -1)
	e.handleEvent(textEvt("muted", now))
	if len(got) != 1 || got[0] != "fresh" {
		t.Fatalf("notified %v", got)
	}
}

// User report: some chats showed numbers. Chats addressed by LID (hidden ID)
// resolve through the LID->phone map to the contact name, else the real phone
// number (never the meaningless LID digits).
func TestResolveNameLID(t *testing.T) {
	lid := types.NewJID("123456789012345", types.HiddenUserServer)
	pn := types.NewJID("972501234567", types.DefaultUserServer)
	contacts := map[types.JID]types.ContactInfo{pn: {Found: true, FullName: "Moshe"}}
	look := nameLookup{
		contact: func(j types.JID) (types.ContactInfo, bool) { c, ok := contacts[j]; return c, ok },
		pnFor:   func(j types.JID) (types.JID, bool) { return pn, j == lid },
	}
	if got := look.resolve(lid); got != "Moshe" {
		t.Fatalf("named: %q", got)
	}
	delete(contacts, pn)
	if got := look.resolve(lid); got != "+972501234567" {
		t.Fatalf("fallback: %q", got)
	}
	if got := look.resolve(pn); got != "" { // phone chats: the UI shows the number
		t.Fatalf("pn chat: %q", got)
	}
}

func TestHistoryArchivedFlag(t *testing.T) {
	e, st, _ := newTestEngine(t)
	hm := &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(alice.String()), ID: proto.String("H1")},
		MessageTimestamp: proto.Uint64(50),
		Message:          &waE2E.Message{Conversation: proto.String("old")},
	}}
	e.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{{
		ID: proto.String(alice.String()), Archived: proto.Bool(true), Messages: []*waHistorySync.HistorySyncMsg{hm},
	}}}})
	if c, _ := st.Chat(alice.String()); !c.Archived {
		t.Fatal("history archived flag ignored")
	}
}

// User report: chats read on the phone stayed unread. The phone syncs
// "mark chat as read" through app state.
func TestMarkChatAsReadEvent(t *testing.T) {
	e, st, sink := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	e.handleEvent(textEvt("B", 101))
	e.handleEvent(&events.MarkChatAsRead{JID: alice, Action: &waSyncAction.MarkChatAsReadAction{Read: proto.Bool(true)}})
	if c, _ := st.Chat(alice.String()); c.Unread != 0 {
		t.Fatalf("unread=%d", c.Unread)
	}
	e.handleEvent(&events.MarkChatAsRead{JID: alice, Action: &waSyncAction.MarkChatAsReadAction{Read: proto.Bool(false)}})
	if c, _ := st.Chat(alice.String()); c.Unread != 1 {
		t.Fatalf("marked unread: unread=%d", c.Unread)
	}
	if sink.count("chat") < 4 {
		t.Fatalf("events=%v", sink.events)
	}
}

// The phone may name a chat by its LID while SlimChat stored it under the
// phone number (or the other way round); events must land on the stored chat.
func TestEventsFindChatByAlternateJID(t *testing.T) {
	e, st, _ := newTestEngine(t)
	lid := types.NewJID("123456789012345", types.HiddenUserServer)
	e.altJID = func(j types.JID) (types.JID, bool) {
		if j == lid {
			return alice, true
		}
		return types.JID{}, false
	}
	e.handleEvent(textEvt("A", 100)) // stored under alice's phone JID
	e.handleEvent(&events.Receipt{
		MessageSource: types.MessageSource{Chat: lid, Sender: lid, IsFromMe: true},
		MessageIDs:    []types.MessageID{"A"}, Type: types.ReceiptTypeReadSelf,
	})
	if c, _ := st.Chat(alice.String()); c.Unread != 0 {
		t.Fatalf("read-self via LID: unread=%d", c.Unread)
	}
	ev := textEvt("B", 101) // a new message addressed by LID joins the same chat
	ev.Info.Chat = lid
	e.handleEvent(ev)
	if chats, _ := st.ListChats(10); len(chats) != 1 || chats[0].Unread != 1 {
		t.Fatalf("chats=%+v", chats)
	}
}

// Read marks from the phone only reach a device that is "online", so the
// engine goes online while the window is open and offline in the tray.
func TestPresenceFollowsWindow(t *testing.T) {
	e, _, _ := newTestEngine(t)
	var sent []bool
	e.presence = func(av bool) error { sent = append(sent, av); return nil }

	e.SetActive(true)
	e.SetActive(false)
	e.handleEvent(&events.Connected{}) // reconnect re-announces the current state
	e.SetActive(true)
	e.handleEvent(&events.Connected{})

	want := []bool{true, false, false, true, true}
	if len(sent) != len(want) {
		t.Fatalf("presence sent %v, want %v", sent, want)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Fatalf("presence sent %v, want %v", sent, want)
		}
	}
}

// A read receipt from one of my own devices on someone else's message means I
// read it elsewhere (sent when my read receipts are on).
func TestOwnReadReceiptMarksChatRead(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.handleEvent(textEvt("m1", 100))
	if c, _ := st.Chat(alice.String()); c.Unread != 1 {
		t.Fatalf("setup: unread %d", c.Unread)
	}
	chat := alice
	e.handleEvent(&events.Receipt{
		MessageSource: types.MessageSource{Chat: chat, Sender: types.NewJID("999", types.DefaultUserServer), IsFromMe: true},
		MessageIDs:    []types.MessageID{"m1"},
		Type:          types.ReceiptTypeRead,
	})
	if c, _ := st.Chat(alice.String()); c.Unread != 0 {
		t.Fatalf("unread %d after own read receipt, want 0", c.Unread)
	}
}

// Channels and Meta AI are non-goals: they never become chats, and ones
// stored by older builds are removed at startup.
func TestChannelsAndBotsIgnored(t *testing.T) {
	e, st, _ := newTestEngine(t)
	for _, chat := range []types.JID{
		types.NewJID("120363401880788594", types.NewsletterServer),
		types.NewJID("1807055946647697", types.BotServer),
	} {
		e.handleEvent(evt(chat, chat, &waE2E.Message{Conversation: proto.String("x")}))
	}
	if chats, _ := st.ListChats(10); len(chats) != 0 {
		t.Fatalf("chats=%+v", chats)
	}
	// left over from an older build
	st.UpsertMessage(model.Message{ID: "n1", ChatJID: "1@newsletter", TS: 1, Kind: "text", Text: "x"})
	st.BumpChat("1@newsletter", 1, "x", true)
	st.UpsertMessage(model.Message{ID: "a1", ChatJID: alice.String(), TS: 1, Kind: "text", Text: "x"})
	st.BumpChat(alice.String(), 1, "x", true)
	e.purgeNonChats()
	if chats, _ := st.ListChats(10); len(chats) != 1 || chats[0].JID != alice.String() {
		t.Fatalf("after purge chats=%+v", chats)
	}
}

func protoEvt(chat, sender types.JID, pm *waE2E.ProtocolMessage) *events.Message {
	return evt(chat, sender, &waE2E.Message{ProtocolMessage: pm})
}

func TestReactionsAddChangeRemove(t *testing.T) {
	e, st, sink := newTestEngine(t)
	e.handleEvent(textEvt("m1", 100))
	react := func(sender types.JID, emoji string) {
		ev := evt(alice, sender, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key:  &waCommon.MessageKey{RemoteJID: proto.String(alice.String()), ID: proto.String("m1")},
			Text: proto.String(emoji),
		}})
		ev.Info.ID = "r-" + emoji
		e.handleEvent(ev)
	}
	react(alice, "👍")
	react(bob, "❤️")
	react(alice, "😂") // alice changes hers
	got, _ := st.MessagesBefore(alice.String(), 0, "", 10)
	if len(got) != 1 || len(got[0].Reactions) != 2 {
		t.Fatalf("reactions %+v", got)
	}
	react(bob, "") // bob removes his
	got, _ = st.MessagesBefore(alice.String(), 0, "", 10)
	if len(got[0].Reactions) != 1 || got[0].Reactions[0].Emoji != "😂" {
		t.Fatalf("after removal %+v", got[0].Reactions)
	}
	if sink.count("msg") < 4 {
		t.Fatalf("reaction changes must re-emit the message: %v", sink.events)
	}
	if c, _ := st.Chat(alice.String()); c.Unread != 1 {
		t.Fatalf("reactions must not count as unread: %d", c.Unread)
	}
}

func TestEditAndRevoke(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.handleEvent(textEvt("m1", 100))
	e.handleEvent(textEvt("m2", 101))
	key := func(id string) *waCommon.MessageKey {
		return &waCommon.MessageKey{RemoteJID: proto.String(alice.String()), ID: proto.String(id)}
	}
	edit := protoEvt(alice, alice, &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key("m1"),
		EditedMessage: &waE2E.Message{Conversation: proto.String("fixed")},
	})
	edit.Info.ID = "e1"
	e.handleEvent(edit)
	rev := protoEvt(alice, alice, &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: key("m2")})
	rev.Info.ID = "e2"
	e.handleEvent(rev)

	m1, _ := st.Message(alice.String(), "m1")
	m2, _ := st.Message(alice.String(), "m2")
	if m1.Text != "fixed" || !m1.Edited {
		t.Fatalf("edit: %+v", m1)
	}
	if !m2.Revoked || m2.Text != "" {
		t.Fatalf("revoke: %+v", m2)
	}
	if c, _ := st.Chat(alice.String()); c.LastPreview != "message deleted" {
		t.Fatalf("preview after deleting the last message: %q", c.LastPreview)
	}
	// someone else cannot delete alice's message in a 1:1 chat... but admins
	// can in groups, so the engine trusts the server and applies any revoke.
}

func TestQuotedSnippetStored(t *testing.T) {
	e, st, _ := newTestEngine(t)
	ev := evt(group, bob, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("answer"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("Q1"), Participant: proto.String(alice.String()),
			QuotedMessage: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("נוף")}}},
	}})
	e.handleEvent(ev)
	m, _ := st.Message(group.String(), "M1")
	if m.QuotedID != "Q1" || m.QuotedSender != alice.String() || m.QuotedText != "📷 נוף" {
		t.Fatalf("quote %+v", m)
	}
}

func TestPollVotesTallied(t *testing.T) {
	e, st, _ := newTestEngine(t)
	poll := evt(group, alice, &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{
		Name:    proto.String("when?"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("fri")}, {OptionName: proto.String("sat")}},
	}})
	poll.Info.ID = "P1"
	e.handleEvent(poll)
	// decryption needs the live client; the test hands back the hashes directly
	e.decryptVote = func(v *events.Message) ([][]byte, error) {
		if v.Info.Sender == bob {
			return whatsmeow.HashPollOptions([]string{"sat"}), nil
		}
		return whatsmeow.HashPollOptions([]string{"fri", "sat"}), nil
	}
	vote := func(sender types.JID) {
		ev := evt(group, sender, &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
			PollCreationMessageKey: &waCommon.MessageKey{RemoteJID: proto.String(group.String()), ID: proto.String("P1")},
		}})
		ev.Info.ID = "V-" + sender.User
		e.handleEvent(ev)
	}
	vote(bob)
	vote(alice)
	vote(bob) // a second vote replaces the first
	m, _ := st.Message(group.String(), "P1")
	if len(m.Votes) != 2 {
		t.Fatalf("votes %+v", m.Votes)
	}
	for _, v := range m.Votes {
		if v.Voter == bob.String() && (len(v.Options) != 1 || v.Options[0] != "sat") {
			t.Fatalf("bob %+v", v)
		}
		if v.Voter == alice.String() && len(v.Options) != 2 {
			t.Fatalf("alice %+v", v)
		}
	}
	page, _ := st.MessagesBefore(group.String(), 0, "", 10)
	if len(page) != 1 || len(page[0].Votes) != 2 {
		t.Fatalf("page must carry votes: %+v", page)
	}
}

func TestTypingAndPresenceEvents(t *testing.T) {
	e, _, sink := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	e.handleEvent(&events.ChatPresence{
		MessageSource: types.MessageSource{Chat: alice, Sender: alice},
		State:         types.ChatPresenceComposing, Media: types.ChatPresenceMediaAudio,
	})
	p, ok := sink.last["typing"].(map[string]any)
	if !ok || p["chat"] != alice.String() || p["state"] != "recording" {
		t.Fatalf("typing %v", sink.last["typing"])
	}
	seen := time.Unix(1700000000, 0)
	e.handleEvent(&events.Presence{From: alice, Unavailable: true, LastSeen: seen})
	pr, ok := sink.last["presence"].(map[string]any)
	if !ok || pr["jid"] != alice.String() || pr["online"] != false || pr["lastSeen"] != int64(1700000000) {
		t.Fatalf("presence %v", sink.last["presence"])
	}
}

// "@972500000002 hi" shows as "@Bob hi": the engine stores who each
// @number is, resolved from contacts, for the UI to swap in.
func TestMentionsResolved(t *testing.T) {
	e, st, _ := newTestEngine(t)
	e.nameOf = func(jid string) string {
		if jid == bob.String() {
			return "Bob"
		}
		return ""
	}
	ev := evt(group, alice, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String("@972500000002 בוא"),
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{bob.String()}},
	}})
	e.handleEvent(ev)
	m, _ := st.Message(group.String(), "M1")
	if m.Extra != `{"mentions":{"972500000002":"Bob"}}` {
		t.Fatalf("extra %q", m.Extra)
	}
}

func TestChatActionsUpdateStore(t *testing.T) {
	e, st, sink := newTestEngine(t)
	e.handleEvent(textEvt("A", 100))
	for _, a := range []string{"pin", "mute", "archive", "unread"} {
		if err := e.ChatAction(context.Background(), alice.String(), a); err != nil {
			t.Fatalf("%s: %v", a, err)
		}
	}
	c, _ := st.Chat(alice.String())
	if !c.Pinned || !c.Muted || !c.Archived || c.Unread == 0 {
		t.Fatalf("chat %+v", c)
	}
	if _, ok := sink.last["chat"]; !ok {
		t.Fatal("no chat event")
	}
	e.ChatAction(context.Background(), alice.String(), "unpin")
	e.ChatAction(context.Background(), alice.String(), "unmute")
	e.ChatAction(context.Background(), alice.String(), "unarchive")
	if c, _ = st.Chat(alice.String()); c.Pinned || c.Muted || c.Archived {
		t.Fatalf("chat %+v", c)
	}
}

func TestStuckConnectionIsExplained(t *testing.T) {
	e, _, sink := newTestEngine(t)
	e.handleEvent(&events.ClientOutdated{})
	p, _ := sink.last["conn"].(map[string]string)
	if p["state"] != "stuck" || !strings.Contains(p["text"], "outdated") {
		t.Fatalf("conn %v", p)
	}
	e.handleEvent(&events.Disconnected{})
	if p, _ := sink.last["conn"].(map[string]string); p["state"] != "offline" {
		t.Fatalf("conn %v", p)
	}
}
