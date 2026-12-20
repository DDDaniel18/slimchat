// Package engine wraps whatsmeow: pairing, connection, and turning WhatsApp
// events into stored messages plus UI events.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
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

// Logger receives whatsmeow's logs; main points it at the log file.
var Logger waLog.Logger = waLog.Noop

// Sink receives UI events. Names: "qr" {code}, "paired", "conn" {state},
// "msg" model.Message, "status" {chat,id,status}, "chat" model.Chat, "loggedOut".
type Sink interface {
	Emit(name string, payload any)
}

// ErrBroadcast refuses sending to status@broadcast or a broadcast list: that
// would post a WhatsApp Status to every contact.
var ErrBroadcast = errors.New("status updates and broadcast lists are not supported")

func isBroadcast(jid string) bool { return strings.HasSuffix(jid, "@"+types.BroadcastServer) }

// notAChat reports JIDs that are never shown as chats: Status and broadcast
// lists, Channels and Meta AI (spec non-goals).
func notAChat(jid string) bool {
	for _, srv := range []string{types.BroadcastServer, types.NewsletterServer, types.BotServer} {
		if strings.HasSuffix(jid, "@"+srv) {
			return true
		}
	}
	return false
}

// purgeNonChats deletes chats an older build stored for non-chats.
func (e *Engine) purgeNonChats() {
	chats, err := e.st.ListChats(100000)
	if err != nil {
		return
	}
	for _, c := range chats {
		if notAChat(c.JID) {
			if err := e.st.DeleteChat(c.JID); err != nil {
				log.Printf("engine: purge %s: %v", c.JID, err)
			}
		}
	}
}

type Engine struct {
	st   *store.Store
	sink Sink

	mu        sync.Mutex
	container *sqlstore.Container
	cli       *whatsmeow.Client // nil in tests

	// altJID maps a one-to-one chat between its phone-number JID and its LID
	// (hidden ID). WhatsApp uses either for the same person.
	altJID func(types.JID) (types.JID, bool)

	// presence marks this device online/offline. The phone sends read marks
	// only to online devices, so we are online while the window is open
	// (like WhatsApp Desktop) and offline in the tray, which keeps the phone
	// ringing for new messages.
	presence func(available bool) error
	active   bool

	media   *mediaCache  // nil until SetMediaDir
	avatars *avatarCache // nil until SetProfileDir

	// nameOf resolves a JID to a display name for @mentions (tests replace it).
	nameOf func(jid string) string

	// OnIncoming, if set, is called for each new live message from someone
	// else in a chat that is not muted (for notifications).
	OnIncoming func(chat model.Chat, m model.Message)

	// decryptVote returns the option hashes of a poll vote (set on connect;
	// tests replace it).
	decryptVote func(v *events.Message) ([][]byte, error)
}

// SetActive reports whether the window is open.
func (e *Engine) SetActive(active bool) {
	e.mu.Lock()
	e.active = active
	send := e.presence
	e.mu.Unlock()
	if send != nil {
		if err := send(active); err != nil {
			log.Printf("engine: presence: %v", err)
		}
	}
}

// chatKey returns the JID a chat is stored under: j itself, or its alternate
// (LID <-> phone) if only that one is stored. New chats keep j.
func (e *Engine) chatKey(j types.JID) string {
	j = j.ToNonAD()
	s := j.String()
	if _, err := e.st.Chat(s); err == nil {
		return s
	}
	if e.altJID != nil {
		if alt, ok := e.altJID(j); ok {
			if _, err := e.st.Chat(alt.ToNonAD().String()); err == nil {
				return alt.ToNonAD().String()
			}
		}
	}
	return s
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
	if n, err := e.st.FailPending(); err == nil && n > 0 {
		log.Printf("engine: %d message(s) left pending by the last run marked failed", n)
	}
	e.purgeNonChats()
	e.container = sqlstore.NewWithDB(e.st.DB(), "sqlite3", Logger)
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
	cli := whatsmeow.NewClient(device, Logger)
	cli.AddEventHandler(e.handleEvent)
	e.mu.Lock()
	e.cli = cli
	e.altJID = func(j types.JID) (types.JID, bool) {
		ctx := context.Background()
		var alt types.JID
		var err error
		switch j.Server {
		case types.HiddenUserServer:
			alt, err = cli.Store.LIDs.GetPNForLID(ctx, j)
		case types.DefaultUserServer:
			alt, err = cli.Store.LIDs.GetLIDForPN(ctx, j)
		default:
			return types.JID{}, false
		}
		return alt, err == nil && !alt.IsEmpty()
	}
	e.decryptVote = func(v *events.Message) ([][]byte, error) {
		pv, err := cli.DecryptPollVote(context.Background(), v)
		if err != nil {
			return nil, err
		}
		return pv.GetSelectedOptions(), nil
	}
	e.presence = func(av bool) error {
		if !cli.IsConnected() || cli.Store.PushName == "" {
			return nil // sent again on Connected / after the push name syncs
		}
		state := types.PresenceUnavailable
		if av {
			state = types.PresenceAvailable
		}
		return cli.SendPresence(context.Background(), state)
	}
	e.mu.Unlock()

	e.sink.Emit("conn", map[string]string{"state": "connecting"})
	linked := cli.Store.ID != nil
	e.announce(linked)
	if linked {
		return cli.Connect()
	}
	return e.Pair(ctx)
}

// announce tells the UI a linked device exists, so a page that asked for the
// state before the client was ready still leaves the QR screen.
func (e *Engine) announce(linked bool) {
	if linked {
		e.sink.Emit("paired", map[string]any{})
	}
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
		if notAChat(v.Info.Chat.String()) {
			return // Status updates and broadcast lists are not chats (spec non-goal)
		}
		if e.applyModifier(v) {
			return
		}
		if v.IsEdit || !displayable(v.Message) {
			return // poll votes and other modifiers not handled yet
		}
		m := FromMessageEvent(v)
		m.ChatJID = e.chatKey(v.Info.Chat)
		e.resolveMentions(&m, v.Message)
		e.storeMessage(m, !v.Info.IsFromMe, v.Info.IsGroup)
	case *events.Receipt:
		e.handleReceipt(v)
	case *events.HistorySync:
		e.handleHistory(v)
	case *events.Connected:
		e.sink.Emit("conn", map[string]string{"state": "online"})
		e.mu.Lock()
		active := e.active
		e.mu.Unlock()
		e.SetActive(active)
		go e.syncLocal()
	case *events.Disconnected:
		e.sink.Emit("conn", map[string]string{"state": "offline"})
	case *events.StreamReplaced:
		e.stuck("SlimChat was opened somewhere else with this link. Restart it to reconnect.")
	case *events.TemporaryBan:
		e.stuck("WhatsApp temporarily blocked this account: " + v.String())
	case *events.ClientOutdated:
		e.stuck("WhatsApp says this version is outdated. Update SlimChat (rebuild with a newer whatsmeow).")
	case *events.ConnectFailure:
		e.stuck(fmt.Sprintf("WhatsApp refused the connection (%d %s).", int(v.Reason), v.Message))
	case *events.PushName:
		if jid := v.JID.ToNonAD().String(); e.refreshName(jid, v.NewPushName) {
			e.emitChat(jid)
		}
	case *events.Contact:
		if jid := v.JID.ToNonAD().String(); e.refreshName(jid, "") {
			e.emitChat(jid)
		}
	case *events.MarkChatAsRead: // read (or marked unread) on the phone
		jid := e.chatKey(v.JID)
		if v.Action.GetRead() {
			e.st.MarkChatRead(jid)
		} else if c, err := e.st.Chat(jid); err == nil && c.Unread == 0 {
			e.st.SetUnread(jid, 1)
		}
		e.emitChat(jid)
	case *events.ChatPresence:
		state := "paused"
		if v.State == types.ChatPresenceComposing {
			state = "typing"
			if v.Media == types.ChatPresenceMediaAudio {
				state = "recording"
			}
		}
		e.sink.Emit("typing", map[string]any{"chat": e.chatKey(v.Chat), "sender": v.Sender.ToNonAD().String(), "state": state})
	case *events.Presence:
		var seen int64
		if !v.LastSeen.IsZero() {
			seen = v.LastSeen.Unix()
		}
		e.sink.Emit("presence", map[string]any{"jid": e.chatKey(v.From), "online": !v.Unavailable, "lastSeen": seen})
	case *events.DeleteForMe: // deleted for me on another device
		e.removeMessage(e.chatKey(v.ChatJID), v.MessageID)
	case *events.Pin:
		jid := e.chatKey(v.JID)
		if err := e.st.SetPinned(jid, v.Action.GetPinned()); err == nil {
			e.emitChat(jid)
		}
	case *events.Mute:
		jid := e.chatKey(v.JID)
		var until int64
		if v.Action.GetMuted() {
			until = -1
			if end := v.Action.GetMuteEndTimestamp(); end > 0 {
				until = end / 1000 // milliseconds
			}
		}
		if err := e.st.SetMuted(jid, until); err == nil {
			e.emitChat(jid)
		}
	case *events.Archive:
		jid := e.chatKey(v.JID)
		if err := e.st.SetArchived(jid, v.Action.GetArchived()); err == nil {
			e.emitChat(jid)
		}
	case *events.AppStateSyncComplete:
		go e.syncLocal()
	case *events.LoggedOut:
		e.sink.Emit("loggedOut", map[string]any{})
		go e.relink()
	}
}

// syncLocal re-applies contact names and archived flags from whatsmeow's local
// stores (no network). Runs after app-state sync and on every connect, since
// the one-time sync may have happened in an earlier run.
func (e *Engine) syncLocal() {
	{
		if chats, err := e.st.ListChats(5000); err == nil {
			for _, c := range chats {
				e.refreshName(c.JID, "")
			}
		}
		e.mu.Lock()
		cli := e.cli
		e.mu.Unlock()
		if cli != nil {
			e.syncSettings(func(jid string) (types.LocalChatSettings, bool) {
				j, err := types.ParseJID(jid)
				if err != nil {
					return types.LocalChatSettings{}, false
				}
				s, err := cli.Store.ChatSettings.GetChatSettings(context.Background(), j)
				return s, err == nil
			})
		}
		e.sink.Emit("chats", map[string]any{})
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
	// "chat" first: the open chat's mark-read logic needs the new unread count.
	e.emitChat(m.ChatJID)
	e.sink.Emit("msg", m)
	if countUnread && e.OnIncoming != nil && time.Since(time.Unix(m.TS, 0)) < 2*time.Minute {
		if c, err := e.st.Chat(m.ChatJID); err == nil && !c.Muted && !c.Archived {
			e.OnIncoming(c, m)
		}
	}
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
		look := nameLookup{
			contact: func(j types.JID) (types.ContactInfo, bool) {
				c, err := cli.Store.Contacts.GetContact(ctx, j)
				return c, err == nil && c.Found
			},
			pnFor: func(j types.JID) (types.JID, bool) {
				pn, err := cli.Store.LIDs.GetPNForLID(ctx, j)
				return pn, err == nil && !pn.IsEmpty()
			},
		}
		return look.resolve(j)
	}
	return ""
}

// nameLookup resolves one-to-one chat names; the funcs wrap whatsmeow's
// contact and LID stores so the logic can be tested without a client.
type nameLookup struct {
	contact func(types.JID) (types.ContactInfo, bool)
	pnFor   func(types.JID) (types.JID, bool)
}

func bestName(c types.ContactInfo) string {
	for _, n := range []string{c.FullName, c.FirstName, c.PushName, c.BusinessName} {
		if n != "" {
			return n
		}
	}
	return ""
}

// resolve returns the contact's name. Phone-number chats with no name return
// "" (the UI shows the number). Chats addressed by LID (a hidden ID that means
// nothing to people) go through the LID->phone map: the phone contact's name,
// else the real phone number.
func (l nameLookup) resolve(j types.JID) string {
	if c, ok := l.contact(j); ok {
		if n := bestName(c); n != "" {
			return n
		}
	}
	if j.Server != types.HiddenUserServer {
		return ""
	}
	pn, ok := l.pnFor(j)
	if !ok {
		return ""
	}
	if c, ok := l.contact(pn); ok {
		if n := bestName(c); n != "" {
			return n
		}
	}
	return "+" + pn.User
}

// refreshName re-resolves a one-to-one chat's name after contact or push-name
// info changes. fallback is used when the contact store has nothing better.
func (e *Engine) refreshName(jid, fallback string) bool {
	c, err := e.st.Chat(jid)
	if err != nil || c.IsGroup {
		return false
	}
	name := e.ChatName(jid)
	if name == "" {
		name = fallback
	}
	if name == "" || name == c.Name {
		return false
	}
	e.st.SetChatMeta(jid, name, false)
	return true
}

func (e *Engine) handleReceipt(r *events.Receipt) {
	chat := e.chatKey(r.Chat)
	switch r.Type {
	case types.ReceiptTypeReadSelf: // read on another of my devices
		e.st.MarkChatRead(chat)
		e.emitChat(chat)
		return
	case types.ReceiptTypeRead, types.ReceiptTypeDelivered:
		if r.IsFromMe && r.Type == types.ReceiptTypeRead { // sent by one of my own devices
			e.st.MarkChatRead(chat) // I read their message on another device
			e.emitChat(chat)
			return
		}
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
		jid := conv.GetID()
		if notAChat(jid) {
			continue
		}
		msgs := FromHistory(conv)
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
		e.st.SetArchived(jid, conv.GetArchived())
		e.ensureChatName(jid, isGroup, model.Message{})
	}
	e.sink.Emit("chats", map[string]any{}) // tell the UI to reload its list once
	debug.FreeOSMemory()                   // history blobs are large; give the memory back now
}

// syncSettings applies the phone's archived, pinned and muted state to every
// stored chat.
func (e *Engine) syncSettings(get func(jid string) (types.LocalChatSettings, bool)) {
	chats, err := e.st.ListChats(5000)
	if err != nil {
		return
	}
	for _, c := range chats {
		s, ok := get(c.JID)
		if !ok || !s.Found {
			continue
		}
		if s.Archived != c.Archived {
			e.st.SetArchived(c.JID, s.Archived)
		}
		if s.Pinned != c.Pinned {
			e.st.SetPinned(c.JID, s.Pinned)
		}
		e.st.SetMuted(c.JID, muteUntil(s.MutedUntil))
	}
}

// muteUntil converts a mute end time to the stored form (-1 forever, 0 none).
func muteUntil(t time.Time) int64 {
	switch {
	case t.IsZero(), t.Unix() == 0:
		return 0
	case t.Unix() < 0 || t.Year() > 9000:
		return -1
	}
	return t.Unix()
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
	if isBroadcast(chatJID) {
		return model.Message{}, ErrBroadcast
	}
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
	var quotedSender, quotedText string
	if quotedID != "" {
		if q, err := e.st.Message(chatJID, quotedID); err == nil {
			quotedText = Preview(q)
			participant := q.SenderJID
			if q.FromMe {
				participant = cli.Store.ID.ToNonAD().String()
			}
			quotedSender = participant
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
		QuotedSender: quotedSender, QuotedText: quotedText, Status: model.StatusPending,
	}
	if msg.ExtendedTextMessage == nil {
		m.QuotedID = ""
	}
	e.storeMessage(m, false, to.Server == types.GroupServer)

	if _, err := cli.SendMessage(ctx, to, msg, whatsmeow.SendRequestExtra{ID: m.ID}); err != nil {
		log.Printf("engine: send: %v", err)
		e.markFailed(chatJID, m.ID)
		m.Status = model.StatusFailed
		return m, err
	}
	e.st.SetStatus(chatJID, m.ID, model.StatusSent)
	m.Status = model.StatusSent
	e.sink.Emit("status", map[string]any{"chat": chatJID, "id": m.ID, "status": m.Status})
	return m, nil
}

// markFailed flags a pending message as not sent and tells the UI.
func (e *Engine) markFailed(chatJID, id string) {
	if err := e.st.MarkFailed(chatJID, id); err != nil {
		log.Printf("engine: mark failed: %v", err)
		return
	}
	if m, err := e.st.Message(chatJID, id); err == nil {
		e.sink.Emit("status", map[string]any{"chat": chatJID, "id": id, "status": m.Status})
	}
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

// applyModifier handles messages that change another message: reactions,
// edits and deletes. It reports whether v was one.
func (e *Engine) applyModifier(v *events.Message) bool {
	chat := e.chatKey(v.Info.Chat)
	sender := v.Info.Sender.ToNonAD().String()
	if r := v.Message.GetReactionMessage(); r != nil {
		e.setReaction(chat, r.GetKey().GetID(), sender, r.GetText(), v.Info.IsFromMe, v.Info.Timestamp.Unix())
		return true
	}
	if v.Message.GetEncReactionMessage() != nil {
		e.mu.Lock()
		cli := e.cli
		e.mu.Unlock()
		if cli != nil {
			if r, err := cli.DecryptReaction(context.Background(), v); err == nil {
				e.setReaction(chat, v.Message.GetEncReactionMessage().GetTargetMessageKey().GetID(), sender, r.GetText(), v.Info.IsFromMe, v.Info.Timestamp.Unix())
			}
		}
		return true
	}
	if pu := v.Message.GetPollUpdateMessage(); pu != nil {
		e.applyVote(chat, pu.GetPollCreationMessageKey().GetID(), sender, v)
		return true
	}
	pm := v.Message.GetProtocolMessage()
	if pm == nil {
		return false
	}
	id := pm.GetKey().GetID()
	switch pm.GetType() {
	case waE2E.ProtocolMessage_REVOKE:
		if err := e.st.RevokeMessage(chat, id); err != nil {
			log.Printf("engine: revoke: %v", err)
		}
	case waE2E.ProtocolMessage_MESSAGE_EDIT:
		var nm model.Message
		fillContent(&nm, pm.GetEditedMessage())
		if err := e.st.EditMessage(chat, id, nm.Text); err != nil {
			log.Printf("engine: edit: %v", err)
		}
	default:
		return true // key shares, history notices, app-state keys...
	}
	e.emitUpdated(chat, id)
	e.refreshPreview(chat)
	return true
}

func (e *Engine) setReaction(chat, id, sender, emoji string, fromMe bool, ts int64) {
	if fromMe {
		sender = "me"
	}
	if err := e.st.SetReaction(chat, id, sender, emoji, fromMe, ts); err != nil {
		log.Printf("engine: reaction: %v", err)
		return
	}
	e.emitUpdated(chat, id)
}

// emitUpdated re-sends a stored message so an open chat redraws it.
func (e *Engine) emitUpdated(chat, id string) {
	if m, err := e.st.Message(chat, id); err == nil {
		e.sink.Emit("msg", m)
	}
}

// refreshPreview recomputes a chat's preview from its latest message.
func (e *Engine) refreshPreview(chat string) {
	last, err := e.st.MessagesBefore(chat, 0, "", 1)
	if err != nil || len(last) == 0 {
		return
	}
	e.st.SetPreview(chat, Preview(last[0]))
	e.emitChat(chat)
}

// applyVote decrypts a poll vote and records the chosen option names.
func (e *Engine) applyVote(chat, pollID, sender string, v *events.Message) {
	if e.decryptVote == nil {
		return
	}
	hashes, err := e.decryptVote(v)
	if err != nil {
		log.Printf("engine: poll vote: %v", err)
		return
	}
	poll, err := e.st.Message(chat, pollID)
	if err != nil || poll.Kind != "poll" {
		return // a vote on a poll we never stored
	}
	var info PollInfo
	json.Unmarshal([]byte(poll.Extra), &info)
	byHash := map[string]string{}
	for _, o := range info.Options {
		byHash[string(whatsmeow.HashPollOptions([]string{o})[0])] = o
	}
	var chosen []string
	for _, h := range hashes {
		if o, ok := byHash[string(h)]; ok {
			chosen = append(chosen, o)
		}
	}
	if v.Info.IsFromMe {
		sender = "me"
	}
	if err := e.st.SetVote(chat, pollID, sender, chosen, v.Info.IsFromMe, v.Info.Timestamp.Unix()); err != nil {
		log.Printf("engine: poll vote: %v", err)
		return
	}
	e.emitUpdated(chat, pollID)
}

// resolveMentions records the display names of @mentioned people in a text
// message's Extra ({"mentions":{"<digits>":"Name"}}).
func (e *Engine) resolveMentions(m *model.Message, msg *waE2E.Message) {
	if m.Kind != "text" || m.Extra != "" {
		return
	}
	jids := msg.GetExtendedTextMessage().GetContextInfo().GetMentionedJID()
	if len(jids) == 0 {
		return
	}
	name := e.nameOf
	if name == nil {
		name = e.ChatName
	}
	mentions := map[string]string{}
	for _, j := range jids {
		user, _, _ := strings.Cut(j, "@")
		if n := name(j); n != "" && !strings.HasPrefix(n, "+") {
			mentions[user] = n
		}
	}
	if len(mentions) == 0 {
		return
	}
	if b, err := json.Marshal(map[string]any{"mentions": mentions}); err == nil {
		m.Extra = string(b)
	}
}

// stuck reports a connection problem that retrying will not fix, so the
// window shows why instead of "Connecting…" forever.
func (e *Engine) stuck(text string) {
	log.Printf("engine: %s", text)
	e.sink.Emit("conn", map[string]string{"state": "stuck", "text": text})
}
