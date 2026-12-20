package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"google.golang.org/protobuf/proto"
	"log"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"go.mau.fi/whatsmeow/proto/waE2E"

	"slimchat/internal/model"
)

// ErrTooOld: WhatsApp only allows edits within 15 minutes.
var ErrTooOld = errors.New("this message can no longer be edited")

// target resolves a stored message into what the build helpers need.
func (e *Engine) target(chat, id string) (to, sender types.JID, fromMe bool, ts int64, err error) {
	m, err := e.st.Message(chat, id)
	if err != nil {
		return to, sender, false, 0, err
	}
	to, err = types.ParseJID(chat)
	if err != nil {
		return to, sender, false, 0, err
	}
	if !m.FromMe && m.SenderJID != "" {
		sender, _ = types.ParseJID(m.SenderJID)
	}
	return to, sender, m.FromMe, m.TS, nil
}

// React sends (or with "" removes) my reaction to a message.
func (e *Engine) React(ctx context.Context, chat, id, emoji string) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return errors.New("not linked")
	}
	to, sender, fromMe, _, err := e.target(chat, id)
	if err != nil {
		return err
	}
	if fromMe {
		sender = cli.Store.ID.ToNonAD()
	}
	if _, err := cli.SendMessage(ctx, to, cli.BuildReaction(to, sender, id, emoji)); err != nil {
		return err
	}
	e.setReaction(chat, id, "me", emoji, true, time.Now().Unix())
	return nil
}

// Edit replaces the text of one of my messages (within 15 minutes).
func (e *Engine) Edit(ctx context.Context, chat, id, text string) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return errors.New("not linked")
	}
	to, _, fromMe, ts, err := e.target(chat, id)
	if err != nil {
		return err
	}
	if !fromMe {
		return errors.New("only your own messages can be edited")
	}
	if time.Since(time.Unix(ts, 0)) > 15*time.Minute {
		return ErrTooOld
	}
	msg := cli.BuildEdit(to, id, &waE2E.Message{Conversation: proto.String(text)})
	if _, err := cli.SendMessage(ctx, to, msg); err != nil {
		return err
	}
	e.st.EditMessage(chat, id, text)
	e.emitUpdated(chat, id)
	e.refreshPreview(chat)
	return nil
}

// Revoke deletes one of my messages for everyone.
func (e *Engine) Revoke(ctx context.Context, chat, id string) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return errors.New("not linked")
	}
	to, _, fromMe, _, err := e.target(chat, id)
	if err != nil {
		return err
	}
	if !fromMe {
		return errors.New("only your own messages can be deleted for everyone")
	}
	if _, err := cli.SendMessage(ctx, to, cli.BuildRevoke(to, types.EmptyJID, id)); err != nil {
		return err
	}
	e.st.RevokeMessage(chat, id)
	e.emitUpdated(chat, id)
	e.refreshPreview(chat)
	return nil
}

// Vote sends my choice in a poll (no options = retract my vote).
func (e *Engine) Vote(ctx context.Context, chat, pollID string, options []string) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return errors.New("not linked")
	}
	to, sender, fromMe, _, err := e.target(chat, pollID)
	if err != nil {
		return err
	}
	if fromMe {
		sender = cli.Store.ID.ToNonAD()
	}
	info := &types.MessageInfo{
		MessageSource: types.MessageSource{Chat: to, Sender: sender, IsFromMe: fromMe, IsGroup: to.Server == types.GroupServer},
		ID:            pollID,
	}
	msg, err := cli.BuildPollVote(ctx, info, options)
	if err != nil {
		return err
	}
	if _, err := cli.SendMessage(ctx, to, msg); err != nil {
		return err
	}
	e.st.SetVote(chat, pollID, "me", options, true, time.Now().Unix())
	e.emitUpdated(chat, pollID)
	return nil
}

// LocationURL returns a map link for a location message.
func (e *Engine) LocationURL(chat, id string) (string, error) {
	m, err := e.st.Message(chat, id)
	if err != nil {
		return "", err
	}
	if m.Kind != "location" {
		return "", errors.New("not a location")
	}
	var li LocationInfo
	if err := json.Unmarshal([]byte(m.Extra), &li); err != nil {
		return "", err
	}
	return fmt.Sprintf("https://www.google.com/maps/search/?api=1&query=%.6f,%.6f", li.Lat, li.Lng), nil
}

// Watch asks for a contact's online/last-seen updates (one-to-one chats).
func (e *Engine) Watch(ctx context.Context, chat string) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	j, err := types.ParseJID(chat)
	if err != nil || cli == nil || j.Server == types.GroupServer {
		return err
	}
	return cli.SubscribePresence(ctx, j)
}

// Typing tells a chat I am typing (true) or stopped (false).
func (e *Engine) Typing(ctx context.Context, chat string, typing bool) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	j, err := types.ParseJID(chat)
	if err != nil || cli == nil {
		return err
	}
	state := types.ChatPresencePaused
	if typing {
		state = types.ChatPresenceComposing
	}
	return cli.SendChatPresence(ctx, j, state, types.ChatPresenceMediaText)
}

// ErrCannotForward: the message kind cannot be forwarded from here.
var ErrCannotForward = errors.New("this message cannot be forwarded")

// forwardContent builds the message to send when forwarding m (with its
// stored media blob). Media is re-sent from the same upload, so nothing is
// downloaded or uploaded again.
func forwardContent(m model.Message, blob []byte) (*waE2E.Message, error) {
	fwd := &waE2E.ContextInfo{IsForwarded: proto.Bool(true), ForwardingScore: proto.Uint32(1)}
	if m.Revoked {
		return nil, ErrCannotForward
	}
	if m.Kind == "text" {
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(m.Text), ContextInfo: fwd}}, nil
	}
	if len(blob) == 0 {
		return nil, ErrCannotForward
	}
	var msg waE2E.Message
	if err := proto.Unmarshal(blob, &msg); err != nil {
		return nil, err
	}
	d := downloadable(&msg)
	if d == nil || d.GetDirectPath() == "" || d.GetDirectPath() == "pending" || len(d.GetMediaKey()) == 0 {
		return nil, ErrCannotForward
	}
	switch {
	case msg.ImageMessage != nil:
		msg.ImageMessage.ContextInfo = fwd
	case msg.VideoMessage != nil:
		msg.VideoMessage.ContextInfo = fwd
	case msg.AudioMessage != nil:
		msg.AudioMessage.ContextInfo = fwd
	case msg.StickerMessage != nil:
		msg.StickerMessage.ContextInfo = fwd
	case msg.DocumentMessage != nil:
		msg.DocumentMessage.ContextInfo = fwd
	}
	return &msg, nil
}

// Forward sends a copy of a stored message to another chat.
func (e *Engine) Forward(ctx context.Context, fromChat, id, toChat string) error {
	if notAChat(toChat) {
		return ErrBroadcast
	}
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return errors.New("not linked")
	}
	src, err := e.st.Message(fromChat, id)
	if err != nil {
		return err
	}
	blob, _ := e.st.MediaBlob(fromChat, id)
	msg, err := forwardContent(src, blob)
	if err != nil {
		return err
	}
	to, err := types.ParseJID(toChat)
	if err != nil {
		return err
	}
	m := model.Message{
		ID: cli.GenerateMessageID(), ChatJID: toChat, SenderJID: cli.Store.ID.ToNonAD().String(),
		FromMe: true, TS: time.Now().Unix(), Kind: src.Kind, Text: src.Text, Extra: src.Extra,
		Forwarded: true, Status: model.StatusPending,
	}
	if src.Kind != "text" {
		m.Media, _ = proto.Marshal(msg)
	}
	e.storeMessage(m, false, to.Server == types.GroupServer)
	if _, err := cli.SendMessage(ctx, to, msg, whatsmeow.SendRequestExtra{ID: m.ID}); err != nil {
		e.markFailed(toChat, m.ID)
		return err
	}
	e.st.SetStatus(toChat, m.ID, model.StatusSent)
	e.sink.Emit("status", map[string]any{"chat": toChat, "id": m.ID, "status": model.StatusSent})
	return nil
}

// DeleteForMe removes a message from this computer and asks my other devices
// to do the same (best effort: the local delete happens either way).
func (e *Engine) DeleteForMe(ctx context.Context, chat, id string) error {
	to, sender, fromMe, ts, err := e.target(chat, id)
	if err != nil {
		return err
	}
	e.removeMessage(chat, id)
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil {
		return nil
	}
	if err := cli.SendAppState(ctx, deleteForMePatch(to, sender, id, fromMe, ts)); err != nil {
		log.Printf("engine: delete for me sync: %v", err)
	}
	return nil
}

func deleteForMePatch(chat, sender types.JID, id string, fromMe bool, ts int64) appstate.PatchInfo {
	isFromMe, senderJID := "0", sender.ToNonAD().String()
	if fromMe {
		isFromMe = "1"
	}
	if fromMe || chat.Server != types.GroupServer {
		senderJID = "0"
	}
	return appstate.PatchInfo{
		Type: appstate.WAPatchRegularHigh,
		Mutations: []appstate.MutationInfo{{
			Index:   []string{appstate.IndexDeleteMessageForMe, chat.String(), id, isFromMe, senderJID},
			Version: 3,
			Value: &waSyncAction.SyncActionValue{DeleteMessageForMeAction: &waSyncAction.DeleteMessageForMeAction{
				DeleteMedia: proto.Bool(true), MessageTimestamp: proto.Int64(ts),
			}},
		}},
	}
}

// removeMessage deletes a message locally and tells the page.
func (e *Engine) removeMessage(chat, id string) {
	if err := e.st.DeleteMessage(chat, id); err != nil {
		log.Printf("engine: delete message: %v", err)
		return
	}
	e.sink.Emit("removed", map[string]any{"chat": chat, "id": id})
	e.refreshPreview(chat)
}

// ChatAction changes a chat's settings here and on my other devices:
// "pin", "unpin", "mute" (forever), "unmute", "archive", "unarchive",
// "unread" (mark as unread).
func (e *Engine) ChatAction(ctx context.Context, chat, action string) error {
	j, err := types.ParseJID(chat)
	if err != nil {
		return err
	}
	c, err := e.st.Chat(chat)
	if err != nil {
		return err
	}
	var patch appstate.PatchInfo
	switch action {
	case "pin", "unpin":
		patch = appstate.BuildPin(j, action == "pin")
		err = e.st.SetPinned(chat, action == "pin")
	case "mute", "unmute":
		patch = appstate.BuildMute(j, action == "mute", 0)
		until := int64(0)
		if action == "mute" {
			until = -1
		}
		err = e.st.SetMuted(chat, until)
	case "archive", "unarchive":
		patch = appstate.BuildArchive(j, action == "archive", time.Unix(c.LastTS, 0), nil)
		err = e.st.SetArchived(chat, action == "archive")
	case "unread":
		patch = appstate.BuildMarkChatAsRead(j, false, time.Unix(c.LastTS, 0), nil)
		if c.Unread == 0 {
			err = e.st.SetUnread(chat, 1)
		}
	default:
		return errors.New("unknown chat action " + action)
	}
	if err != nil {
		return err
	}
	e.emitChat(chat)
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli != nil {
		if err := cli.SendAppState(ctx, patch); err != nil {
			log.Printf("engine: chat %s sync: %v", action, err)
		}
	}
	return nil
}
