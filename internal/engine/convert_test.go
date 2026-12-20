package engine

import (
	"encoding/json"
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

func TestConvertMedia(t *testing.T) {
	thumb := []byte{0xff, 0xd8, 1, 2}
	cases := []struct {
		msg              *waE2E.Message
		kind, text, mime string
		w, h, secs       int
		name             string
	}{
		{&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("כיתוב"), Mimetype: proto.String("image/jpeg"),
			Width: proto.Uint32(800), Height: proto.Uint32(600), JPEGThumbnail: thumb, DirectPath: proto.String("/p")}},
			"image", "כיתוב", "image/jpeg", 800, 600, 0, ""},
		{&waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), Seconds: proto.Uint32(12),
			Width: proto.Uint32(320), Height: proto.Uint32(240), DirectPath: proto.String("/p")}},
			"video", "", "video/mp4", 320, 240, 12, ""},
		{&waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(7), Mimetype: proto.String("audio/ogg; codecs=opus"), DirectPath: proto.String("/p")}},
			"ptt", "", "audio/ogg; codecs=opus", 0, 0, 7, ""},
		{&waE2E.Message{AudioMessage: &waE2E.AudioMessage{Seconds: proto.Uint32(70), Mimetype: proto.String("audio/mpeg"), DirectPath: proto.String("/p")}},
			"audio", "", "audio/mpeg", 0, 0, 70, ""},
		{&waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/webp"), Width: proto.Uint32(512), Height: proto.Uint32(512), DirectPath: proto.String("/p")}},
			"sticker", "", "image/webp", 512, 512, 0, ""},
		{&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"), Mimetype: proto.String("application/pdf"), FileLength: proto.Uint64(2048), DirectPath: proto.String("/p")}},
			"document", "", "application/pdf", 0, 0, 0, "a.pdf"},
	}
	for _, c := range cases {
		m := FromMessageEvent(evt(alice, alice, c.msg))
		if m.Kind != c.kind || m.Text != c.text || len(m.Media) == 0 {
			t.Errorf("%s: kind=%q text=%q media=%d", c.kind, m.Kind, m.Text, len(m.Media))
			continue
		}
		var x MediaInfo
		if err := json.Unmarshal([]byte(m.Extra), &x); err != nil {
			t.Fatalf("%s: extra %q: %v", c.kind, m.Extra, err)
		}
		if x.Mime != c.mime || x.W != c.w || x.H != c.h || x.Secs != c.secs || x.Name != c.name {
			t.Errorf("%s: extra %+v", c.kind, x)
		}
		if c.kind == "image" && x.Thumb != "data:image/jpeg;base64,/9gBAg==" {
			t.Errorf("thumb %q", x.Thumb)
		}
		var back waE2E.Message
		if err := proto.Unmarshal(m.Media, &back); err != nil || downloadable(&back) == nil {
			t.Errorf("%s: media blob does not give back a downloadable: %v", c.kind, err)
		}
	}
}

func TestPreviewLabels(t *testing.T) {
	cases := map[string]model.Message{
		"📷 Photo":         {Kind: "image"},
		"📷 נוף":           {Kind: "image", Text: "נוף"},
		"🎤 Voice message": {Kind: "ptt"},
		"Sticker":         {Kind: "sticker"},
		"📄 a.pdf":         {Kind: "document", Extra: `{"name":"a.pdf"}`},
		"🎥 Video":         {Kind: "video"},
	}
	for want, m := range cases {
		if got := Preview(m); got != want {
			t.Errorf("Preview(%+v) = %q, want %q", m, got, want)
		}
	}
}

func TestConvertLocationContactPoll(t *testing.T) {
	loc := FromMessageEvent(evt(alice, alice, &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
		DegreesLatitude: proto.Float64(32.0853), DegreesLongitude: proto.Float64(34.7818), Name: proto.String("תל אביב"),
	}}))
	var li LocationInfo
	json.Unmarshal([]byte(loc.Extra), &li)
	if loc.Kind != "location" || li.Lat != 32.0853 || li.Lng != 34.7818 || li.Name != "תל אביב" {
		t.Fatalf("location %+v %+v", loc, li)
	}

	vc := "BEGIN:VCARD\nVERSION:3.0\nFN:Dana Cohen\nTEL;type=CELL;waid=972500000003:+972 50-000-0003\nEND:VCARD"
	ct := FromMessageEvent(evt(alice, alice, &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Dana"), Vcard: proto.String(vc)}}))
	var ci ContactInfo
	json.Unmarshal([]byte(ct.Extra), &ci)
	if ct.Kind != "contact" || ci.Name != "Dana" || len(ci.Phones) != 1 || ci.Phones[0] != "+972 50-000-0003" {
		t.Fatalf("contact %+v %+v", ct, ci)
	}

	poll := FromMessageEvent(evt(alice, alice, &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{
		Name: proto.String("מתי נפגשים?"), SelectableOptionsCount: proto.Uint32(1),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("שישי")}, {OptionName: proto.String("שבת")}},
	}}))
	var pi PollInfo
	json.Unmarshal([]byte(poll.Extra), &pi)
	if poll.Kind != "poll" || poll.Text != "מתי נפגשים?" || len(pi.Options) != 2 || pi.Options[1] != "שבת" || pi.Max != 1 {
		t.Fatalf("poll %+v %+v", poll, pi)
	}
	if Preview(poll) != "📊 מתי נפגשים?" || Preview(loc) != "📍 תל אביב" || Preview(ct) != "👤 Dana" {
		t.Fatalf("previews %q %q %q", Preview(poll), Preview(loc), Preview(ct))
	}
}

func TestMoreMessageTypes(t *testing.T) {
	text := func(msg *waE2E.Message) model.Message {
		var m model.Message
		fillContent(&m, msg)
		return m
	}
	ptv := text(&waE2E.Message{PtvMessage: &waE2E.VideoMessage{Seconds: proto.Uint32(7)}})
	if ptv.Kind != "video" {
		t.Errorf("round video: %+v", ptv)
	}
	cases := map[string]*waE2E.Message{
		"📅 Dinner\nat 8":            {EventMessage: &waE2E.EventMessage{Name: proto.String("Dinner"), Description: proto.String("at 8")}},
		"👥 Group invite: Friends":   {GroupInviteMessage: &waE2E.GroupInviteMessage{GroupName: proto.String("Friends")}},
		"Pick one":                  {ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("Pick one")}},
		"Yes":                       {ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{Response: &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: "Yes"}}},
		"Menu":                      {ListMessage: &waE2E.ListMessage{Description: proto.String("Menu")}},
		"Pizza":                     {ListResponseMessage: &waE2E.ListResponseMessage{Title: proto.String("Pizza")}},
		"📞 Scheduled call: Standup": {ScheduledCallCreationMessage: &waE2E.ScheduledCallCreationMessage{Title: proto.String("Standup")}},
	}
	for want, msg := range cases {
		if m := text(msg); m.Kind != "text" || m.Text != want {
			t.Errorf("want %q got %+v", want, m)
		}
	}
	for name, msg := range map[string]*waE2E.Message{
		"pin":    {PinInChatMessage: &waE2E.PinInChatMessage{}},
		"keep":   {KeepInChatMessage: &waE2E.KeepInChatMessage{}},
		"album":  {AlbumMessage: &waE2E.AlbumMessage{}},
		"event":  {EncEventResponseMessage: &waE2E.EncEventResponseMessage{}},
		"secret": {SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{}},
	} {
		if displayable(msg) {
			t.Errorf("%s should not be a row", name)
		}
	}
}
