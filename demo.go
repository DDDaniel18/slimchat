package main

// Dev-only demo mode (--demo): a throwaway database with sample chats and an
// engine stand-in, so the UI can be checked and measured without linking.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"slimchat/internal/model"
	"slimchat/internal/store"
)

type demoEngine struct {
	st   *store.Store
	sink interface{ Emit(string, any) }
}

func (d *demoEngine) Paired() bool               { return true }
func (d *demoEngine) Pair(context.Context) error { return nil }
func (d *demoEngine) MarkRead(_ context.Context, chat string) error {
	d.st.MarkChatRead(chat)
	if c, err := d.st.Chat(chat); err == nil {
		d.sink.Emit("chat", c)
	}
	return nil
}
func (d *demoEngine) SendText(_ context.Context, chat, text, quoted string) (model.Message, error) {
	m := model.Message{ID: fmt.Sprint(time.Now().UnixNano()), ChatJID: chat, FromMe: true,
		TS: time.Now().Unix(), Kind: "text", Text: text, Status: model.StatusSent}
	d.st.UpsertMessage(m)
	d.st.BumpChat(chat, m.TS, text, false)
	if c, err := d.st.Chat(chat); err == nil {
		d.sink.Emit("chat", c)
	}
	d.sink.Emit("msg", m)
	go func() { // pretend the other side reads it and answers with a long reply
		time.Sleep(700 * time.Millisecond)
		d.st.SetStatus(chat, m.ID, model.StatusRead)
		d.sink.Emit("status", map[string]any{"chat": chat, "id": m.ID, "status": model.StatusRead})
		r := model.Message{ID: fmt.Sprint("r", time.Now().UnixNano()), ChatJID: chat, SenderJID: chat,
			TS: time.Now().Unix(), Kind: "text", Status: model.StatusRead,
			Text: "תשובה ארוכה שתופסת כמה שורות כדי לבדוק גלילה\nsecond line of the reply\nthird line, and a fairly long one so it wraps inside the bubble at this width\nlast line"}
		d.st.UpsertMessage(r)
		d.st.BumpChat(chat, r.TS, r.Text, true)
		if c, err := d.st.Chat(chat); err == nil {
			d.sink.Emit("chat", c)
		}
		d.sink.Emit("msg", r)
	}()
	return m, nil
}

func openDemo() (*store.Store, error) {
	path := filepath.Join(os.TempDir(), "slimchat-demo.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(path + suffix)
	}
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	family := "120363000000000001@g.us"
	mom := "972500000001@s.whatsapp.net"
	yossi := "972500000002@s.whatsapp.net"
	st.SetChatMeta(family, "משפחה 👨‍👩‍👧", true)
	st.SetChatMeta(mom, "אמא", false)
	st.SetChatMeta(yossi, "Yossi", false)
	add := func(chat, id, sender, name string, fromMe bool, ago int64, text, kind string, unread bool) {
		m := model.Message{ID: id, ChatJID: chat, SenderJID: sender, SenderName: name, FromMe: fromMe,
			TS: now - ago, Kind: kind, Text: text, Status: model.StatusRead}
		st.UpsertMessage(m)
		st.BumpChat(chat, m.TS, text, unread)
	}
	for i := 0; i < 200; i++ { // long history to exercise paging and the virtual list
		add(yossi, fmt.Sprint("y", i), yossi, "Yossi", i%3 == 0, int64(86400*3+(200-i)*60),
			demoText(i), "text", false)
	}
	add(yossi, "y-last", yossi, "Yossi", false, 3600, "Are we still on for tomorrow? 🙂", "text", false)
	add(mom, "m1", mom, "אמא", false, 7200, "היי, מה שלומך?", "text", false)
	add(mom, "m2", "", "", true, 7000, "All good! עובד על פרויקט חדש", "text", false)
	add(mom, "m3", mom, "אמא", false, 600, "תבוא לארוחת שישי?", "text", true)
	add(family, "f1", "972500000003@s.whatsapp.net", "Dana", false, 900, "[photo] מהטיול", "unsupported", true)
	add(family, "f2", "972500000004@s.whatsapp.net", "אבא", false, 300, "יפה מאוד! when are you back?", "text", true)
	add(family, "f3", "972500000004@s.whatsapp.net", "אבא", false, 120, "<b>not bold</b> <img src=x onerror=alert(1)>", "text", true)
	return st, nil
}

// demoText varies message length like a real chat: most short, some long
// multi-line ones, so row heights are far from the list's estimate.
func demoText(i int) string {
	switch i % 5 {
	case 0:
		return fmt.Sprintf("message %d — הודעה ארוכה מספר %d\nשורה שנייה\nline three is long enough to wrap around inside the bubble at the normal window width\nשורה רביעית\nfifth", i, i)
	case 3:
		return fmt.Sprintf("message %d\nwith a second line", i)
	}
	return fmt.Sprintf("message %d — הודעה מספר %d", i, i)
}
