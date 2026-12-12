package engine

import (
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"slimchat/internal/model"
)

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
	// A bare group key share carries no content of its own.
	if msg.SenderKeyDistributionMessage != nil {
		var probe model.Message
		fillContent(&probe, msg)
		return probe.Text != "[message]"
	}
	return true
}

func fillContent(m *model.Message, msg *waE2E.Message) {
	m.Kind = "text"
	if t := msg.GetConversation(); t != "" {
		m.Text = t
		return
	}
	if x := msg.GetExtendedTextMessage(); x != nil {
		m.Text = x.GetText()
		if ci := x.GetContextInfo(); ci != nil {
			m.QuotedID = ci.GetStanzaID()
			m.Forwarded = ci.GetIsForwarded()
		}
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
	r := []rune(m.Text)
	if len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return m.Text
}
