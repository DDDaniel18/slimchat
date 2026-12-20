package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"go.mau.fi/whatsmeow/proto/waE2E"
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
