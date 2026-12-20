package engine

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"slimchat/internal/model"

	"google.golang.org/protobuf/proto"
)

// MediaInfo is the Extra JSON of a media message: what the UI needs to lay
// it out before the file is downloaded.
type MediaInfo struct {
	Mime  string `json:"mime,omitempty"`
	W     int    `json:"w,omitempty"`
	H     int    `json:"h,omitempty"`
	Secs  int    `json:"secs,omitempty"`
	Name  string `json:"name,omitempty"`
	Size  uint64 `json:"size,omitempty"`
	Thumb string `json:"thumb,omitempty"` // data: URL of the embedded JPEG thumbnail
	Anim  bool   `json:"anim,omitempty"`  // animated sticker
}

func thumbURL(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
}

// fillMedia handles photo, video, audio, voice, sticker and document
// messages. It keeps only the media sub-message as Media (enough to download
// the file later) and returns false for anything else.
func fillMedia(m *model.Message, msg *waE2E.Message) bool {
	var info MediaInfo
	keep := &waE2E.Message{}
	switch {
	case msg.GetImageMessage() != nil:
		x := msg.GetImageMessage()
		m.Kind, m.Text, keep.ImageMessage = "image", x.GetCaption(), x
		info = MediaInfo{Mime: x.GetMimetype(), W: int(x.GetWidth()), H: int(x.GetHeight()), Size: x.GetFileLength(), Thumb: thumbURL(x.GetJPEGThumbnail())}
		setContext(m, x.GetContextInfo())
	case msg.GetVideoMessage() != nil:
		x := msg.GetVideoMessage()
		m.Kind, m.Text, keep.VideoMessage = "video", x.GetCaption(), x
		info = MediaInfo{Mime: x.GetMimetype(), W: int(x.GetWidth()), H: int(x.GetHeight()), Secs: int(x.GetSeconds()), Size: x.GetFileLength(), Thumb: thumbURL(x.GetJPEGThumbnail()), Anim: x.GetGifPlayback()}
		setContext(m, x.GetContextInfo())
	case msg.GetAudioMessage() != nil:
		x := msg.GetAudioMessage()
		m.Kind, keep.AudioMessage = "audio", x
		if x.GetPTT() {
			m.Kind = "ptt"
		}
		info = MediaInfo{Mime: x.GetMimetype(), Secs: int(x.GetSeconds()), Size: x.GetFileLength()}
		setContext(m, x.GetContextInfo())
	case msg.GetStickerMessage() != nil:
		x := msg.GetStickerMessage()
		m.Kind, keep.StickerMessage = "sticker", x
		info = MediaInfo{Mime: x.GetMimetype(), W: int(x.GetWidth()), H: int(x.GetHeight()), Size: x.GetFileLength(), Anim: x.GetIsAnimated()}
		setContext(m, x.GetContextInfo())
	case msg.GetDocumentMessage() != nil:
		x := msg.GetDocumentMessage()
		m.Kind, m.Text, keep.DocumentMessage = "document", x.GetCaption(), x
		info = MediaInfo{Mime: x.GetMimetype(), Name: x.GetFileName(), Size: x.GetFileLength(), Thumb: thumbURL(x.GetJPEGThumbnail())}
		setContext(m, x.GetContextInfo())
	default:
		return false
	}
	if b, err := proto.Marshal(keep); err == nil {
		m.Media = b
	}
	if b, err := json.Marshal(info); err == nil {
		m.Extra = string(b)
	}
	return true
}

func setContext(m *model.Message, ci *waE2E.ContextInfo) {
	if ci == nil {
		return
	}
	m.QuotedID = ci.GetStanzaID()
	m.Forwarded = ci.GetIsForwarded()
	if q := ci.GetQuotedMessage(); q != nil && m.QuotedID != "" {
		var qm model.Message
		fillContent(&qm, q)
		qm.Media, qm.QuotedID = nil, ""
		m.QuotedText = Preview(qm)
		m.QuotedSender = ci.GetParticipant()
	}
}

type LocationInfo struct {
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	Name    string  `json:"name,omitempty"`
	Address string  `json:"address,omitempty"`
	Thumb   string  `json:"thumb,omitempty"`
	Live    bool    `json:"live,omitempty"`
}

type ContactInfo struct {
	Name   string   `json:"name"`
	Phones []string `json:"phones,omitempty"`
}

type PollInfo struct {
	Options []string `json:"options"`
	Max     int      `json:"max"` // how many options one voter may pick (0 = any)
}

// vcardPhones pulls the TEL values out of a vCard.
func vcardPhones(vc string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(vc, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(strings.ToUpper(line), "TEL") {
			continue
		}
		if _, v, ok := strings.Cut(line, ":"); ok && v != "" {
			out = append(out, v)
		}
	}
	return out
}

// fillRich handles locations, shared contacts and polls.
func fillRich(m *model.Message, msg *waE2E.Message) bool {
	var extra any
	switch {
	case msg.GetLocationMessage() != nil:
		x := msg.GetLocationMessage()
		m.Kind = "location"
		extra = LocationInfo{Lat: x.GetDegreesLatitude(), Lng: x.GetDegreesLongitude(), Name: x.GetName(), Address: x.GetAddress(), Thumb: thumbURL(x.GetJPEGThumbnail())}
		setContext(m, x.GetContextInfo())
	case msg.GetLiveLocationMessage() != nil:
		x := msg.GetLiveLocationMessage()
		m.Kind, m.Text = "location", x.GetCaption()
		extra = LocationInfo{Lat: x.GetDegreesLatitude(), Lng: x.GetDegreesLongitude(), Thumb: thumbURL(x.GetJPEGThumbnail()), Live: true}
		setContext(m, x.GetContextInfo())
	case msg.GetContactMessage() != nil:
		x := msg.GetContactMessage()
		m.Kind = "contact"
		extra = ContactInfo{Name: x.GetDisplayName(), Phones: vcardPhones(x.GetVcard())}
		setContext(m, x.GetContextInfo())
	case msg.GetContactsArrayMessage() != nil:
		x := msg.GetContactsArrayMessage()
		m.Kind = "contact"
		ci := ContactInfo{Name: x.GetDisplayName()}
		for _, c := range x.GetContacts() {
			ci.Phones = append(ci.Phones, vcardPhones(c.GetVcard())...)
		}
		extra = ci
		setContext(m, x.GetContextInfo())
	default:
		p := msg.GetPollCreationMessage()
		if p == nil {
			p = msg.GetPollCreationMessageV2()
		}
		if p == nil {
			p = msg.GetPollCreationMessageV3()
		}
		if p == nil {
			return false
		}
		m.Kind, m.Text = "poll", p.GetName()
		pi := PollInfo{Max: int(p.GetSelectableOptionsCount())}
		for _, o := range p.GetOptions() {
			pi.Options = append(pi.Options, o.GetOptionName())
		}
		extra = pi
		setContext(m, p.GetContextInfo())
	}
	if b, err := json.Marshal(extra); err == nil {
		m.Extra = string(b)
	}
	return true
}

// downloadable returns the media part of a stored Media blob.
func downloadable(msg *waE2E.Message) whatsmeow.DownloadableMessage {
	msg = normalize(msg)
	switch {
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage()
	case msg.GetAudioMessage() != nil:
		return msg.GetAudioMessage()
	case msg.GetStickerMessage() != nil:
		return msg.GetStickerMessage()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage()
	}
	return nil
}

// FromMessageEvent turns a whatsmeow message event into a stored message.
// Kinds M1 cannot render become Kind "unsupported" with a placeholder text.
func FromMessageEvent(e *events.Message) model.Message {
	m := model.Message{
		ID:         e.Info.ID,
		ChatJID:    e.Info.Chat.String(),
		SenderJID:  e.Info.Sender.ToNonAD().String(),
		SenderName: e.Info.PushName,
		FromMe:     e.Info.IsFromMe,
		TS:         e.Info.Timestamp.Unix(),
	}
	if m.FromMe {
		m.Status = model.StatusSent
	}
	fillContent(&m, e.Message)
	return m
}

// FromHistory converts one history-sync conversation into stored messages.
func FromHistory(conv *waHistorySync.Conversation) []model.Message {
	chat, _ := types.ParseJID(conv.GetID())
	var out []model.Message
	for _, hm := range conv.GetMessages() {
		w := hm.GetMessage()
		if w == nil || w.GetKey() == nil {
			continue
		}
		// live events arrive unwrapped; history needs it done here
		// (disappearing-message chats, view once, document with caption)
		content := events.UnwrapMessage(w.GetMessage())
		if !displayable(content) {
			continue
		}
		key := w.GetKey()
		m := model.Message{
			ID:         key.GetID(),
			ChatJID:    chat.String(),
			FromMe:     key.GetFromMe(),
			TS:         int64(w.GetMessageTimestamp()),
			SenderName: w.GetPushName(),
		}
		switch {
		case m.FromMe:
			m.Status = model.StatusRead // old own messages: no live ticks to track
		case w.GetParticipant() != "":
			m.SenderJID = w.GetParticipant()
		case key.GetParticipant() != "":
			m.SenderJID = key.GetParticipant()
		default:
			m.SenderJID = chat.String()
		}
		fillContent(&m, content)
		out = append(out, m)
	}
	return out
}

// displayable reports whether a message becomes its own row. Reactions,
// protocol messages (edits, deletes, key shares) and poll votes modify other
// messages; M3 handles them, M1 skips them.
func displayable(msg *waE2E.Message) bool {
	if msg == nil || msg.ReactionMessage != nil || msg.ProtocolMessage != nil || msg.PollUpdateMessage != nil {
		return false
	}
	// bookkeeping that WhatsApp itself never shows as a bubble
	if msg.PinInChatMessage != nil || msg.KeepInChatMessage != nil || msg.AlbumMessage != nil ||
		msg.EncEventResponseMessage != nil || msg.SecretEncryptedMessage != nil || msg.MessageHistoryBundle != nil ||
		msg.MessageHistoryNotice != nil || msg.PlaceholderMessage != nil || msg.StickerSyncRmrMessage != nil ||
		msg.EncCommentMessage != nil || msg.PollAddOptionMessage != nil || msg.GroupRootKeyShare != nil ||
		msg.RootSecretDistributeMessage != nil || msg.Call != nil || msg.Chat != nil {
		return false
	}
	// A bare group key share carries no content of its own.
	if msg.SenderKeyDistributionMessage != nil {
		var probe model.Message
		fillContent(&probe, msg)
		return probe.Text != "[message]"
	}
	return true
}

// normalize maps message variants onto the kinds we render: round video
// notes and "instant" media are ordinary videos and photos.
func normalize(msg *waE2E.Message) *waE2E.Message {
	if msg.VideoMessage == nil && (msg.PtvMessage != nil || msg.InstantVideoMessage != nil) {
		c := proto.Clone(msg).(*waE2E.Message)
		c.VideoMessage = c.PtvMessage
		if c.VideoMessage == nil {
			c.VideoMessage = c.InstantVideoMessage
		}
		c.PtvMessage, c.InstantVideoMessage = nil, nil
		return c
	}
	if msg.ImageMessage == nil && msg.InstantImageMessage != nil {
		c := proto.Clone(msg).(*waE2E.Message)
		c.ImageMessage, c.InstantImageMessage = c.InstantImageMessage, nil
		return c
	}
	return msg
}

// textOf renders the text-like message kinds (events, invites, business
// buttons and lists) as plain text.
func textOf(msg *waE2E.Message) (string, *waE2E.ContextInfo, bool) {
	join := func(a, b string) string {
		if a != "" && b != "" {
			return a + "\n" + b
		}
		return a + b
	}
	switch {
	case msg.EventMessage != nil:
		x := msg.EventMessage
		return join("📅 "+x.GetName(), x.GetDescription()), x.GetContextInfo(), true
	case msg.GroupInviteMessage != nil:
		x := msg.GroupInviteMessage
		return join("👥 Group invite: "+x.GetGroupName(), x.GetCaption()), x.GetContextInfo(), true
	case msg.ButtonsMessage != nil:
		x := msg.ButtonsMessage
		return x.GetContentText(), x.GetContextInfo(), x.GetContentText() != ""
	case msg.ButtonsResponseMessage != nil:
		x := msg.ButtonsResponseMessage
		return x.GetSelectedDisplayText(), x.GetContextInfo(), x.GetSelectedDisplayText() != ""
	case msg.TemplateButtonReplyMessage != nil:
		x := msg.TemplateButtonReplyMessage
		return x.GetSelectedDisplayText(), x.GetContextInfo(), x.GetSelectedDisplayText() != ""
	case msg.ListMessage != nil:
		x := msg.ListMessage
		return join(x.GetTitle(), x.GetDescription()), x.GetContextInfo(), x.GetTitle()+x.GetDescription() != ""
	case msg.ListResponseMessage != nil:
		x := msg.ListResponseMessage
		return x.GetTitle(), x.GetContextInfo(), x.GetTitle() != ""
	case msg.TemplateMessage != nil:
		h := msg.TemplateMessage.GetHydratedTemplate()
		return h.GetHydratedContentText(), msg.TemplateMessage.GetContextInfo(), h.GetHydratedContentText() != ""
	case msg.InteractiveMessage != nil:
		t := msg.InteractiveMessage.GetBody().GetText()
		return t, msg.InteractiveMessage.GetContextInfo(), t != ""
	case msg.InteractiveResponseMessage != nil:
		t := msg.InteractiveResponseMessage.GetBody().GetText()
		return t, msg.InteractiveResponseMessage.GetContextInfo(), t != ""
	case msg.ScheduledCallCreationMessage != nil:
		return "📞 Scheduled call: " + msg.ScheduledCallCreationMessage.GetTitle(), nil, true
	case msg.CallLogMesssage != nil:
		if msg.CallLogMesssage.GetIsVideo() {
			return "📹 Video call", nil, true
		}
		return "📞 Voice call", nil, true
	case msg.RequestPhoneNumberMessage != nil:
		return "📞 Asked for your phone number", nil, true
	case msg.ProductMessage != nil:
		p := msg.ProductMessage.GetProduct()
		return join("🛍 "+p.GetTitle(), p.GetDescription()), msg.ProductMessage.GetContextInfo(), true
	}
	return "", nil, false
}

func fillContent(m *model.Message, msg *waE2E.Message) {
	msg = normalize(msg)
	m.Kind = "text"
	if t := msg.GetConversation(); t != "" {
		m.Text = t
		return
	}
	if x := msg.GetExtendedTextMessage(); x != nil {
		m.Text = x.GetText()
		setContext(m, x.GetContextInfo())
		return
	}
	if fillMedia(m, msg) || fillRich(m, msg) {
		return
	}
	if t, ctx, ok := textOf(msg); ok {
		m.Text = t
		setContext(m, ctx)
		return
	}
	m.Kind = "unsupported"
	label, caption := placeholder(msg)
	m.Text = label
	if caption != "" {
		m.Text += " " + caption
	}
}

func placeholder(msg *waE2E.Message) (label, caption string) {
	switch {
	case msg.GetImageMessage() != nil:
		return "[photo]", msg.GetImageMessage().GetCaption()
	case msg.GetVideoMessage() != nil:
		return "[video]", msg.GetVideoMessage().GetCaption()
	case msg.GetAudioMessage() != nil:
		if msg.GetAudioMessage().GetPTT() {
			return "[voice message]", ""
		}
		return "[audio]", ""
	case msg.GetDocumentMessage() != nil:
		return "[file] " + msg.GetDocumentMessage().GetFileName(), msg.GetDocumentMessage().GetCaption()
	case msg.GetStickerMessage() != nil:
		return "[sticker]", ""
	case msg.GetPollCreationMessage() != nil || msg.GetPollCreationMessageV2() != nil || msg.GetPollCreationMessageV3() != nil:
		return "[poll]", ""
	case msg.GetLocationMessage() != nil || msg.GetLiveLocationMessage() != nil:
		return "[location]", ""
	case msg.GetContactMessage() != nil || msg.GetContactsArrayMessage() != nil:
		return "[contact]", ""
	}
	return "[message]", ""
}

// Preview is the one-line text shown under a chat name.
func Preview(m model.Message) string {
	if m.Revoked {
		return "message deleted"
	}
	label := ""
	switch m.Kind {
	case "image":
		label = "📷 Photo"
	case "video":
		label = "🎥 Video"
	case "ptt":
		label = "🎤 Voice message"
	case "audio":
		label = "🎵 Audio"
	case "sticker":
		label = "Sticker"
	case "poll":
		label = "📊 Poll"
	case "location":
		var x LocationInfo
		json.Unmarshal([]byte(m.Extra), &x)
		label = "📍 Location"
		if x.Name != "" {
			label = "📍 " + x.Name
		}
		if x.Live {
			label = "📍 Live location"
		}
	case "contact":
		var x ContactInfo
		json.Unmarshal([]byte(m.Extra), &x)
		label = "👤 " + x.Name
	case "document":
		var x MediaInfo
		json.Unmarshal([]byte(m.Extra), &x)
		label = "📄 " + x.Name
		if x.Name == "" {
			label = "📄 File"
		}
	}
	if label != "" {
		if m.Text == "" || m.Kind == "document" || m.Kind == "contact" || (m.Kind == "location" && m.Text == "") {
			return label
		}
		label = strings.Fields(label)[0] + " " // caption after the icon
	}
	r := []rune(label + m.Text)
	if len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return string(r)
}
