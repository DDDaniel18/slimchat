// Package engine wraps whatsmeow: pairing, connection, and turning WhatsApp
// events into stored messages plus UI events.
package engine

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"slimchat/internal/model"
	"slimchat/internal/store"
)

// Sink receives UI events. Names: "qr" {code}, "paired", "conn" {state},
// "msg" model.Message, "status" {chat,id,status}, "chat" model.Chat, "loggedOut".
type Sink interface {
	Emit(name string, payload any)
}

type Engine struct {
	st   *store.Store
	sink Sink

	mu        sync.Mutex
	container *sqlstore.Container
	cli       *whatsmeow.Client // nil in tests
}

func newEngine(st *store.Store, sink Sink) *Engine {
	return &Engine{st: st, sink: sink}
}

// New creates the engine; Start connects it.
func New(st *store.Store, sink Sink) (*Engine, error) {
	return newEngine(st, sink), nil
}

// Paired reports whether a linked device is stored.
func (e *Engine) Paired() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cli != nil && e.cli.Store.ID != nil
}

// Start opens the device store and connects, pairing by QR if needed.
func (e *Engine) Start(ctx context.Context) error {
	e.container = sqlstore.NewWithDB(e.st.DB(), "sqlite3", waLog.Noop)
	if err := e.container.Upgrade(ctx); err != nil {
		return err
	}
	return e.connect(ctx)
}

func (e *Engine) connect(ctx context.Context) error {
	device, err := e.container.GetFirstDevice(ctx)
	if err != nil {
		return err
	}
	cli := whatsmeow.NewClient(device, waLog.Noop)
	cli.AddEventHandler(e.handleEvent)
	e.mu.Lock()
	e.cli = cli
	e.mu.Unlock()

	e.sink.Emit("conn", map[string]string{"state": "connecting"})
	if cli.Store.ID != nil {
		return cli.Connect()
	}
	return e.Pair(ctx)
}

// Pair shows QR codes until the phone links or the codes run out. After a
// timeout the UI emits "qr" with an empty code and offers a reload, which
// calls Pair again.
func (e *Engine) Pair(ctx context.Context) error {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID != nil {
		return nil
	}
	cli.Disconnect()
	ch, err := cli.GetQRChannel(ctx)
	if err != nil {
		return err
	}
	if err := cli.Connect(); err != nil {
		return err
	}
	go func() {
		for item := range ch {
			switch item.Event {
			case whatsmeow.QRChannelEventCode:
				e.sink.Emit("qr", map[string]string{"code": item.Code})
			case whatsmeow.QRChannelSuccess.Event:
				e.sink.Emit("paired", map[string]any{})
			default:
				e.sink.Emit("qr", map[string]string{"code": ""})
			}
		}
	}()
	return nil
}

func (e *Engine) handleEvent(evt any) {
	switch v := evt.(type) {
	case *events.Message:
		if v.IsEdit || !displayable(v.Message) {
			return // edits, reactions, deletes, poll votes: M3
		}
		e.storeMessage(FromMessageEvent(v), !v.Info.IsFromMe, v.Info.IsGroup)
	case *events.Receipt:
		e.handleReceipt(v)
	case *events.HistorySync:
		e.handleHistory(v)
	case *events.Connected:
		e.sink.Emit("conn", map[string]string{"state": "online"})
	case *events.Disconnected, *events.StreamReplaced:
		e.sink.Emit("conn", map[string]string{"state": "offline"})
	case *events.LoggedOut:
		e.sink.Emit("loggedOut", map[string]any{})
		go e.relink()
	}
}

// storeMessage saves a live message, bumps its chat and tells the UI.
// A duplicate delivery changes nothing.
func (e *Engine) storeMessage(m model.Message, countUnread, isGroup bool) {
	inserted, err := e.st.UpsertMessage(m)
	if err != nil {
		log.Printf("engine: store message: %v", err)
		return
	}
	if !inserted {
		return
	}
	if err := e.st.BumpChat(m.ChatJID, m.TS, Preview(m), countUnread); err != nil {
		log.Printf("engine: bump chat: %v", err)
	}
	e.ensureChatName(m.ChatJID, isGroup, m)
	e.sink.Emit("msg", m)
	e.emitChat(m.ChatJID)
}

func (e *Engine) emitChat(jid string) {
	if c, err := e.st.Chat(jid); err == nil {
		e.sink.Emit("chat", c)
	}
}

// ensureChatName fills in a chat's display name the first time it is seen.
func (e *Engine) ensureChatName(jid string, isGroup bool, m model.Message) {
	c, err := e.st.Chat(jid)
	if err != nil || c.Name != "" {
		return
	}
	if isGroup {
		e.st.SetChatMeta(jid, "", true)
		go func() { // network lookup: keep it off the event goroutine
			if name := e.ChatName(jid); name != "" {
				e.st.SetChatMeta(jid, name, true)
				e.emitChat(jid)
			}
		}()
		return
	}
	name := e.ChatName(jid)
	if name == "" && !m.FromMe {
		name = m.SenderName
	}
	e.st.SetChatMeta(jid, name, false)
}

// ChatName resolves a display name: group subject, then contact full name,
// first name, push name, business name, then the phone number.
func (e *Engine) ChatName(jid string) string {
	j, err := types.ParseJID(jid)
	if err != nil {
		return ""
	}
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if j.Server == types.GroupServer {
			if info, err := cli.GetGroupInfo(ctx, j); err == nil {
				return info.Name
			}
			return ""
		}
		if c, err := cli.Store.Contacts.GetContact(ctx, j); err == nil && c.Found {
			for _, n := range []string{c.FullName, c.FirstName, c.PushName, c.BusinessName} {
				if n != "" {
					return n
				}
			}
		}
	}
	if j.Server == types.DefaultUserServer {
		return "+" + j.User
	}
	return ""
}

func (e *Engine) handleReceipt(r *events.Receipt) {
	chat := r.Chat.String()
	switch r.Type {
	case types.ReceiptTypeReadSelf: // read on another of my devices
		e.st.MarkChatRead(chat)
		e.emitChat(chat)
		return
	case types.ReceiptTypeRead, types.ReceiptTypeDelivered:
	default:
		return
	}
	status := model.StatusDelivered
	if r.Type == types.ReceiptTypeRead {
		status = model.StatusRead
	}
	for _, id := range r.MessageIDs {
		if err := e.st.SetStatus(chat, id, status); err != nil {
			continue
		}
		if m, err := e.st.Message(chat, id); err == nil {
			e.sink.Emit("status", map[string]any{"chat": chat, "id": id, "status": m.Status})
		}
	}
}

func (e *Engine) handleHistory(h *events.HistorySync) {
	for _, conv := range h.Data.GetConversations() {
		msgs := FromHistory(conv)
		jid := conv.GetID()
		isGroup := strings.HasSuffix(jid, "@"+types.GroupServer)
		var latest *model.Message
		for i := range msgs {
			if _, err := e.st.UpsertMessage(msgs[i]); err != nil {
				log.Printf("engine: history message: %v", err)
				continue
			}
			if latest == nil || msgs[i].TS >= latest.TS {
				latest = &msgs[i]
			}
		}
		if latest != nil {
			e.st.BumpChat(jid, latest.TS, Preview(*latest), false)
		} else if _, err := e.st.Chat(jid); err != nil {
			continue // nothing to show for an empty, unknown chat
		}
		name := conv.GetName()
		if name == "" {
			name = conv.GetDisplayName()
		}
		e.st.SetChatMeta(jid, name, isGroup)
		e.st.SetUnread(jid, int(conv.GetUnreadCount()))
		e.ensureChatName(jid, isGroup, model.Message{})
	}
	e.sink.Emit("chats", map[string]any{}) // tell the UI to reload its list once
}

// relink drops the dead device and starts QR pairing again.
func (e *Engine) relink() {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil {
		return
	}
	ctx := context.Background()
	cli.Disconnect()
	if cli.Store.ID != nil {
		_ = cli.Store.Delete(ctx)
	}
	if err := e.connect(ctx); err != nil {
		log.Printf("engine: relink: %v", err)
	}
}

// SendText sends a text (optionally quoting quotedID) and returns the stored
// message. It is saved as pending first so it shows instantly.
func (e *Engine) SendText(ctx context.Context, chatJID, text, quotedID string) (model.Message, error) {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return model.Message{}, errors.New("not linked")
	}
	to, err := types.ParseJID(chatJID)
	if err != nil {
		return model.Message{}, err
	}
	msg := &waE2E.Message{Conversation: proto.String(text)}
	if quotedID != "" {
		if q, err := e.st.Message(chatJID, quotedID); err == nil {
			participant := q.SenderJID
			if q.FromMe {
				participant = cli.Store.ID.ToNonAD().String()
			}
			msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String(text),
				ContextInfo: &waE2E.ContextInfo{
					StanzaID:      proto.String(quotedID),
					Participant:   proto.String(participant),
					QuotedMessage: &waE2E.Message{Conversation: proto.String(q.Text)},
				},
			}}
		}
	}
	m := model.Message{
		ID: cli.GenerateMessageID(), ChatJID: chatJID, SenderJID: cli.Store.ID.ToNonAD().String(),
		FromMe: true, TS: time.Now().Unix(), Kind: "text", Text: text, QuotedID: quotedID,
		Status: model.StatusPending,
	}
	if msg.ExtendedTextMessage == nil {
		m.QuotedID = ""
	}
	e.storeMessage(m, false, to.Server == types.GroupServer)

	if _, err := cli.SendMessage(ctx, to, msg, whatsmeow.SendRequestExtra{ID: m.ID}); err != nil {
		return m, err
	}
	e.st.SetStatus(chatJID, m.ID, model.StatusSent)
	m.Status = model.StatusSent
	e.sink.Emit("status", map[string]any{"chat": chatJID, "id": m.ID, "status": m.Status})
	return m, nil
}

// MarkRead sends read receipts for the chat's unread incoming messages and
// clears its unread count.
func (e *Engine) MarkRead(ctx context.Context, chatJID string) error {
	c, err := e.st.Chat(chatJID)
	if err != nil || c.Unread == 0 {
		return err
	}
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli != nil && cli.Store.ID != nil {
		chat, err := types.ParseJID(chatJID)
		if err != nil {
			return err
		}
		msgs, _ := e.st.MessagesBefore(chatJID, 0, "", c.Unread+20)
		bySender := map[string][]types.MessageID{}
		left := c.Unread
		for i := len(msgs) - 1; i >= 0 && left > 0; i-- {
			if !msgs[i].FromMe {
				bySender[msgs[i].SenderJID] = append(bySender[msgs[i].SenderJID], msgs[i].ID)
				left--
			}
		}
		for sender, ids := range bySender {
			s, _ := types.ParseJID(sender)
			if err := cli.MarkRead(ctx, ids, time.Now(), chat, s); err != nil {
				log.Printf("engine: mark read: %v", err)
			}
		}
	}
	if err := e.st.MarkChatRead(chatJID); err != nil {
		return err
	}
	e.emitChat(chatJID)
	return nil
}
