package store

import (
	"fmt"
	"testing"
	"time"

	"slimchat/internal/model"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func msg(chat, id string, ts int64) model.Message {
	return model.Message{ID: id, ChatJID: chat, SenderJID: "s@x", TS: ts, Kind: "text", Text: "hi"}
}

func TestUpsertMessageDedup(t *testing.T) {
	s := open(t)
	ins, err := s.UpsertMessage(msg("c", "1", 10))
	if err != nil || !ins {
		t.Fatalf("first insert: inserted=%v err=%v", ins, err)
	}
	ins, err = s.UpsertMessage(msg("c", "1", 10))
	if err != nil || ins {
		t.Fatalf("second insert: inserted=%v err=%v", ins, err)
	}
	var n int
	s.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&n)
	if n != 1 {
		t.Fatalf("rows=%d want 1", n)
	}
}

func TestStatusNeverLowers(t *testing.T) {
	s := open(t)
	s.UpsertMessage(msg("c", "1", 10))
	s.SetStatus("c", "1", 3)
	s.SetStatus("c", "1", 1)
	m := msg("c", "1", 10)
	m.Status = 1
	s.UpsertMessage(m)
	got, _ := s.MessagesBefore("c", 0, "", 10)
	if len(got) != 1 || got[0].Status != 3 {
		t.Fatalf("status=%v want 3", got)
	}
}

func TestListChatsOrder(t *testing.T) {
	s := open(t)
	s.UpsertChat(model.Chat{JID: "A", LastTS: 1, Pinned: true})
	s.UpsertChat(model.Chat{JID: "B", LastTS: 5})
	s.UpsertChat(model.Chat{JID: "C", LastTS: 3})
	got, err := s.ListChats(10)
	if err != nil {
		t.Fatal(err)
	}
	var order string
	for _, c := range got {
		order += c.JID
	}
	if order != "ABC" {
		t.Fatalf("order=%q want ABC", order)
	}
}

func TestBumpChatUnread(t *testing.T) {
	s := open(t)
	s.BumpChat("c", 10, "first", true)
	s.BumpChat("c", 20, "second", true)
	chats, _ := s.ListChats(10)
	if chats[0].Unread != 2 || chats[0].LastPreview != "second" {
		t.Fatalf("got %+v", chats[0])
	}
	s.MarkChatRead("c")
	s.BumpChat("c", 15, "older", false)
	chats, _ = s.ListChats(10)
	if chats[0].Unread != 0 || chats[0].LastPreview != "second" || chats[0].LastTS != 20 {
		t.Fatalf("got %+v", chats[0])
	}
}

func TestMessagesBeforePaging(t *testing.T) {
	s := open(t)
	for i := int64(1); i <= 120; i++ {
		s.UpsertMessage(msg("c", string(rune('a'+i%26))+string(rune(i)), i))
	}
	page, _ := s.MessagesBefore("c", 0, "", 50)
	if len(page) != 50 || page[0].TS != 71 || page[49].TS != 120 {
		t.Fatalf("latest page: len=%d first=%d last=%d", len(page), page[0].TS, page[len(page)-1].TS)
	}
	page, _ = s.MessagesBefore("c", 71, "", 50)
	if len(page) != 50 || page[0].TS != 21 || page[49].TS != 70 {
		t.Fatalf("older page: len=%d first=%d last=%d", len(page), page[0].TS, page[len(page)-1].TS)
	}
}

func TestHebrewRoundTrip(t *testing.T) {
	s := open(t)
	m := msg("c", "1", 1)
	m.Text = "היי, mixed עברית 123"
	s.UpsertMessage(m)
	got, _ := s.MessagesBefore("c", 0, "", 1)
	if got[0].Text != m.Text {
		t.Fatalf("got %q", got[0].Text)
	}
}

func TestChatMetaAndUnread(t *testing.T) {
	s := open(t)
	s.BumpChat("g", 10, "hi", true)
	s.SetChatMeta("g", "Family", true)
	s.SetUnread("g", 7)
	c, err := s.Chat("g")
	if err != nil || c.Name != "Family" || !c.IsGroup || c.Unread != 7 || c.LastPreview != "hi" {
		t.Fatalf("chat=%+v err=%v", c, err)
	}
	s.SetChatMeta("g", "", true) // empty name never wipes a known one
	if c, _ = s.Chat("g"); c.Name != "Family" {
		t.Fatalf("name wiped: %+v", c)
	}
	if _, err := s.Chat("missing"); err == nil {
		t.Fatal("want error for missing chat")
	}
}

func TestMessageLookup(t *testing.T) {
	s := open(t)
	s.UpsertMessage(msg("c", "1", 10))
	m, err := s.Message("c", "1")
	if err != nil || m.ID != "1" || m.SenderJID != "s@x" {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	if _, err := s.Message("c", "nope"); err == nil {
		t.Fatal("want error for missing message")
	}
}

func TestPagingSameSecondBoundary(t *testing.T) {
	s := open(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		s.UpsertMessage(msg("c", id, 100)) // all in the same second
	}
	first, _ := s.MessagesBefore("c", 0, "", 2)
	oldest := first[0]
	rest, _ := s.MessagesBefore("c", oldest.TS, oldest.ID, 10)
	if len(first)+len(rest) != 4 {
		t.Fatalf("first=%v rest=%v", first, rest)
	}
}

// Review #3: failed and stale pending messages.
func TestFailPending(t *testing.T) {
	s := open(t)
	p := msg("c", "p", 1)
	p.FromMe, p.Status = true, model.StatusPending
	s.UpsertMessage(p)
	sent := msg("c", "s", 2)
	sent.FromMe, sent.Status = true, model.StatusSent
	s.UpsertMessage(sent)
	if n, err := s.FailPending(); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	a, _ := s.Message("c", "p")
	b, _ := s.Message("c", "s")
	if a.Status != model.StatusFailed || b.Status != model.StatusSent {
		t.Fatalf("p=%d s=%d", a.Status, b.Status)
	}
	s.SetStatus("c", "p", model.StatusSent) // a late ack still wins
	if a, _ = s.Message("c", "p"); a.Status != model.StatusSent {
		t.Fatalf("after ack p=%d", a.Status)
	}
}

// Review #7: a write transaction (read-then-write, like whatsmeow's session
// update) must not fail with SQLITE_BUSY when another connection writes in
// between.
func TestConcurrentWriteTransactions(t *testing.T) {
	s := open(t)
	s.UpsertChat(model.Chat{JID: "x"})
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	tx.QueryRow(`SELECT COUNT(*) FROM chats`).Scan(&n)
	done := make(chan error, 1)
	go func() { _, err := s.DB().Exec(`UPDATE chats SET unread = 5 WHERE jid = 'x'`); done <- err }()
	time.Sleep(300 * time.Millisecond)
	if _, err := tx.Exec(`UPDATE chats SET name = 'n' WHERE jid = 'x'`); err != nil {
		t.Fatalf("tx write: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("other write: %v", err)
	}
}

func TestSetArchived(t *testing.T) {
	s := open(t)
	s.BumpChat("c", 1, "x", false)
	s.SetArchived("c", true)
	if c, _ := s.Chat("c"); !c.Archived {
		t.Fatal("not archived")
	}
	s.SetArchived("missing", true) // unknown chat: no row created
	if _, err := s.Chat("missing"); err == nil {
		t.Fatal("created a chat")
	}
}

func TestMediaBlobStoredSeparately(t *testing.T) {
	s := open(t)
	m := model.Message{ChatJID: "c", ID: "1", TS: 1, Kind: "image", Media: []byte{1, 2, 3}}
	if _, err := s.UpsertMessage(m); err != nil {
		t.Fatal(err)
	}
	b, err := s.MediaBlob("c", "1")
	if err != nil || string(b) != string([]byte{1, 2, 3}) {
		t.Fatalf("blob %v err %v", b, err)
	}
	page, _ := s.MessagesBefore("c", 0, "", 10)
	if len(page) != 1 || page[0].Media != nil {
		t.Fatalf("pages must not carry media blobs: %+v", page)
	}
}

func TestDeleteMessage(t *testing.T) {
	s := open(t)
	s.UpsertMessage(model.Message{ChatJID: "c", ID: "1", TS: 1, Kind: "text", Text: "a"})
	s.SetReaction("c", "1", "x", "👍", false, 2)
	if err := s.DeleteMessage("c", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Message("c", "1"); err == nil {
		t.Fatal("message still there")
	}
}

func TestSearchMessages(t *testing.T) {
	s := open(t)
	for i, txt := range []string{"נפגש מחר בשמונה", "Pizza tonight?", "100% sure", "pizza again", "other"} {
		s.UpsertMessage(model.Message{ChatJID: "c", ID: fmt.Sprint(i), TS: int64(i + 1), Kind: "text", Text: txt})
	}
	s.UpsertMessage(model.Message{ChatJID: "d", ID: "x", TS: 9, Kind: "text", Text: "pizza elsewhere"})
	got, _ := s.SearchMessages("c", "PIZZA", 10)
	if len(got) != 2 || got[0].Text != "pizza again" {
		t.Fatalf("pizza: %+v", got)
	}
	if got, _ := s.SearchMessages("c", "מחר", 10); len(got) != 1 {
		t.Fatalf("hebrew: %+v", got)
	}
	if got, _ := s.SearchMessages("c", "%", 10); len(got) != 1 || got[0].Text != "100% sure" {
		t.Fatalf("percent is literal: %+v", got)
	}
	if got, _ := s.SearchMessages("c", "  ", 10); len(got) != 0 {
		t.Fatal("blank query")
	}
}

func TestSearchAllChats(t *testing.T) {
	s := open(t)
	s.UpsertMessage(model.Message{ChatJID: "c", ID: "1", TS: 1, Kind: "text", Text: "pizza here"})
	s.UpsertMessage(model.Message{ChatJID: "d", ID: "2", TS: 2, Kind: "text", Text: "pizza there"})
	got, _ := s.SearchMessages("", "pizza", 10)
	if len(got) != 2 || got[0].ChatJID != "d" || got[1].ChatJID != "c" {
		t.Fatalf("%+v", got)
	}
}
