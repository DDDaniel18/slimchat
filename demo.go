package main

// Dev-only demo mode (--demo): a throwaway database with sample chats and an
// engine stand-in, so the UI can be checked and measured without linking.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"slimchat/internal/model"
	"slimchat/internal/opus"
	"slimchat/internal/store"
)

type demoEngine struct {
	notify func(title, body string)
	st     *store.Store
	sink   interface{ Emit(string, any) }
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
		TS: time.Now().Unix(), Kind: "text", Text: text, Status: model.StatusSent, QuotedID: quoted}
	if q, err := d.st.Message(chat, quoted); quoted != "" && err == nil {
		m.QuotedText, m.QuotedSender = q.Text, q.SenderJID
	}
	d.st.UpsertMessage(m)
	d.st.BumpChat(chat, m.TS, text, false)
	if c, err := d.st.Chat(chat); err == nil {
		d.sink.Emit("chat", c)
	}
	d.sink.Emit("msg", m)
	go func() { // pretend the other side reads it and answers with a long reply
		d.sink.Emit("typing", map[string]any{"chat": chat, "sender": chat, "state": "typing"})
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
		if d.notify != nil {
			d.notify("Demo", "תשובה ארוכה שתופסת כמה שורות")
		}
	}()
	return m, nil
}

func (d *demoEngine) emitMsg(chat, id string) {
	if m, err := d.st.Message(chat, id); err == nil {
		d.sink.Emit("msg", m)
	}
}
func (d *demoEngine) React(_ context.Context, chat, id, emoji string) error {
	d.st.SetReaction(chat, id, "me", emoji, true, time.Now().Unix())
	d.emitMsg(chat, id)
	return nil
}
func (d *demoEngine) Edit(_ context.Context, chat, id, text string) error {
	d.st.EditMessage(chat, id, text)
	d.emitMsg(chat, id)
	return nil
}
func (d *demoEngine) Revoke(_ context.Context, chat, id string) error {
	d.st.RevokeMessage(chat, id)
	d.emitMsg(chat, id)
	return nil
}

func (d *demoEngine) Vote(_ context.Context, chat, id string, options []string) error {
	d.st.SetVote(chat, id, "me", options, true, time.Now().Unix())
	d.emitMsg(chat, id)
	return nil
}
func (d *demoEngine) LocationURL(chat, id string) (string, error) {
	return "https://www.google.com/maps/search/?api=1&query=32.0853,34.7818", nil
}

// SendFile "sends" a picked file by showing it as a document/photo at once.
func (d *demoEngine) SendFile(_ context.Context, chat, path, name, caption string) error {
	dir := filepath.Join(os.TempDir(), "slimchat-demo-media")
	os.MkdirAll(dir, 0o755)
	id := fmt.Sprint("up", time.Now().UnixNano())
	os.Rename(path, filepath.Join(dir, id))
	m := model.Message{ID: id, ChatJID: chat, FromMe: true, TS: time.Now().Unix(), Kind: "document",
		Text: caption, Status: model.StatusSent, Extra: fmt.Sprintf(`{"name":%q}`, name)}
	d.st.UpsertMessage(m)
	d.emitMsg(chat, id)
	return nil
}

// SendVoice converts the recording like the real engine and shows it.
func (d *demoEngine) SendVoice(_ context.Context, chat, path string) error {
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	tr, err := opus.ParseWebM(data)
	if err != nil {
		return err
	}
	dir := filepath.Join(os.TempDir(), "slimchat-demo-media")
	os.MkdirAll(dir, 0o755)
	id := fmt.Sprint("up", time.Now().UnixNano())
	f, err := os.Create(filepath.Join(dir, id))
	if err != nil {
		return err
	}
	tr.WriteOgg(f)
	f.Close()
	m := model.Message{ID: id, ChatJID: chat, FromMe: true, TS: time.Now().Unix(), Kind: "ptt",
		Status: model.StatusSent, Extra: fmt.Sprintf(`{"mime":"audio/ogg; codecs=opus","secs":%d}`, int(tr.Duration()+0.5))}
	d.st.UpsertMessage(m)
	d.emitMsg(chat, id)
	return nil
}

func (d *demoEngine) Watch(_ context.Context, chat string) error {
	go func() {
		time.Sleep(300 * time.Millisecond)
		d.sink.Emit("presence", map[string]any{"jid": chat, "online": false, "lastSeen": time.Now().Add(-25 * time.Minute).Unix()})
	}()
	return nil
}
func (d *demoEngine) Typing(context.Context, string, bool) error { return nil }

func (d *demoEngine) Forward(_ context.Context, fromChat, id, toChat string) error {
	src, err := d.st.Message(fromChat, id)
	if err != nil {
		return err
	}
	m := model.Message{ID: fmt.Sprint("fw", time.Now().UnixNano()), ChatJID: toChat, FromMe: true, TS: time.Now().Unix(),
		Kind: src.Kind, Text: src.Text, Extra: src.Extra, Forwarded: true, Status: model.StatusSent}
	d.st.UpsertMessage(m)
	d.st.BumpChat(toChat, m.TS, m.Text, false)
	if c, err := d.st.Chat(toChat); err == nil {
		d.sink.Emit("chat", c)
	}
	d.emitMsg(toChat, m.ID)
	return nil
}

// Avatar draws a coloured square for Dana and none for everyone else, so
// both the picture and the initials fallback can be seen.
func (d *demoEngine) Avatar(_ context.Context, jid string, big bool) (string, error) {
	if jid != "972500000003@s.whatsapp.net" {
		return "", errors.New("no picture")
	}
	p := filepath.Join(os.TempDir(), "slimchat-demo-media", "avatar-dana.png")
	if _, err := os.Stat(p); err != nil {
		os.MkdirAll(filepath.Dir(p), 0o755)
		img := image.NewRGBA(image.Rect(0, 0, 96, 96))
		for y := 0; y < 96; y++ {
			for x := 0; x < 96; x++ {
				img.Set(x, y, color.RGBA{uint8(200 + x/2), uint8(80 + y), 120, 255})
			}
		}
		f, err := os.Create(p)
		if err != nil {
			return "", err
		}
		png.Encode(f, img)
		f.Close()
	}
	return p, nil
}

func (d *demoEngine) ChatInfo(_ context.Context, jid string) (model.Info, error) {
	c, _ := d.st.Chat(jid)
	in := model.Info{JID: jid, Name: c.Name, IsGroup: c.IsGroup}
	if c.IsGroup {
		in.About = "קבוצת המשפחה 🏡 — תמונות, עדכונים ותיאומים"
		in.Created = time.Now().Add(-400 * 24 * time.Hour).Unix()
		in.Members = []model.Member{{JID: "me", Name: "You", Me: true, Admin: true},
			{JID: "972500000004@s.whatsapp.net", Name: "אבא", Admin: true},
			{JID: "972500000003@s.whatsapp.net", Name: "Dana"}}
	} else {
		in.Phone = "+" + strings.Split(jid, "@")[0]
		in.About = "בעבודה 💼"
		if in.Name == "" {
			in.Name = c.Name
		}
	}
	return in, nil
}

func (d *demoEngine) DeleteForMe(_ context.Context, chat, id string) error {
	if err := d.st.DeleteMessage(chat, id); err != nil {
		return err
	}
	d.sink.Emit("removed", map[string]any{"chat": chat, "id": id})
	return nil
}

func (d *demoEngine) ChatAction(_ context.Context, chat, action string) error {
	switch action {
	case "pin", "unpin":
		d.st.SetPinned(chat, action == "pin")
	case "mute", "unmute":
		until := int64(0)
		if action == "mute" {
			until = -1
		}
		d.st.SetMuted(chat, until)
	case "archive", "unarchive":
		d.st.SetArchived(chat, action == "archive")
	case "unread":
		d.st.SetUnread(chat, 1)
	}
	if c, err := d.st.Chat(chat); err == nil {
		d.sink.Emit("chat", c)
	}
	return nil
}

// MediaFile serves generated sample files: a picture for photos and
// stickers, a beep for voice notes.
func (d *demoEngine) MediaFile(_ context.Context, chat, id string) (string, string, error) {
	dir := filepath.Join(os.TempDir(), "slimchat-demo-media")
	os.MkdirAll(dir, 0o755)
	if strings.HasPrefix(id, "up") {
		if m, err := d.st.Message(chat, id); err == nil && m.Kind == "ptt" {
			return filepath.Join(dir, id), "audio/ogg; codecs=opus", nil
		}
		return filepath.Join(dir, id), "application/octet-stream", nil
	}
	switch id {
	case "f1", "f1b":
		p := filepath.Join(dir, id+".png")
		if _, err := os.Stat(p); err != nil {
			w, h := 600, 400
			if id == "f1b" {
				w, h = 256, 256
			}
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 160, 255})
				}
			}
			f, err := os.Create(p)
			if err != nil {
				return "", "", err
			}
			png.Encode(f, img)
			f.Close()
		}
		return p, "image/png", nil
	case "f1c":
		p := filepath.Join(dir, "beep.wav")
		if _, err := os.Stat(p); err != nil {
			os.WriteFile(p, demoWAV(), 0o644)
		}
		return p, "audio/wav", nil
	}
	return "", "", errors.New("no demo media")
}

// demoWAV is two seconds of a 440Hz tone.
func demoWAV() []byte {
	const rate, secs = 8000, 2
	n := rate * secs
	b := make([]byte, 44+n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], rate)
	binary.LittleEndian.PutUint16(b[32:], 1)
	binary.LittleEndian.PutUint16(b[34:], 8)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(n))
	for i := 0; i < n; i++ {
		b[44+i] = uint8(128 + 60*math.Sin(2*math.Pi*440*float64(i)/rate))
	}
	return b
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
	media := func(chat, id, sender, name string, ago int64, kind, text, extra string) {
		m := model.Message{ID: id, ChatJID: chat, SenderJID: sender, SenderName: name,
			TS: now - ago, Kind: kind, Text: text, Status: model.StatusRead, Extra: extra}
		st.UpsertMessage(m)
		st.BumpChat(chat, m.TS, text, true)
	}
	media(family, "f1", "972500000003@s.whatsapp.net", "Dana", 900, "image", "מהטיול", `{"mime":"image/png","w":1200,"h":800}`)
	media(family, "f1b", "972500000003@s.whatsapp.net", "Dana", 880, "sticker", "", `{"mime":"image/png","w":512,"h":512}`)
	media(family, "f1c", "972500000003@s.whatsapp.net", "Dana", 860, "ptt", "", `{"mime":"audio/wav","secs":2}`)
	media(family, "f1d", "972500000003@s.whatsapp.net", "Dana", 840, "document", "", `{"mime":"application/pdf","name":"חשבונית.pdf","size":48213}`)
	media(family, "f1f", "972500000004@s.whatsapp.net", "אבא", 810, "poll", "מתי נפגשים?", `{"options":["שישי בערב","שבת בצהריים","ראשון"],"max":1}`)
	st.SetVote(family, "f1f", "972500000003@s.whatsapp.net", []string{"שישי בערב"}, false, now-800)
	st.SetVote(family, "f1f", "972500000004@s.whatsapp.net", []string{"שבת בצהריים"}, false, now-790)
	media(family, "f1g", "972500000003@s.whatsapp.net", "Dana", 805, "location", "", `{"lat":32.0853,"lng":34.7818,"name":"Dizengoff Center","address":"Dizengoff St 50, Tel Aviv"}`)
	media(family, "f1h", "972500000003@s.whatsapp.net", "Dana", 803, "contact", "", `{"name":"Yossi Levi","phones":["+972 50-000-0002"]}`)
	media(family, "f1e", "972500000003@s.whatsapp.net", "Dana", 820, "video", "", `{"mime":"video/mp4","w":640,"h":360,"secs":75}`)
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
