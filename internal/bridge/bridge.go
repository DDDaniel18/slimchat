// Package bridge connects the engine and store to the WebView: Go methods
// bound into JS as api_*, and engine events pushed into the page.
package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"slimchat/internal/model"
	"slimchat/internal/store"
)

// Engine is the part of engine.Engine the UI drives.
type Engine interface {
	SendText(ctx context.Context, chat, text, quotedID string) (model.Message, error)
	MarkRead(ctx context.Context, chat string) error
	Pair(ctx context.Context) error
	Paired() bool
	MediaFile(ctx context.Context, chat, id string) (path, mimeType string, err error)
	React(ctx context.Context, chat, id, emoji string) error
	Edit(ctx context.Context, chat, id, text string) error
	Revoke(ctx context.Context, chat, id string) error
	Vote(ctx context.Context, chat, pollID string, options []string) error
	LocationURL(chat, id string) (string, error)
	SendFile(ctx context.Context, chat, path, name, caption string) error
	SendVoice(ctx context.Context, chat, path string) error
	Watch(ctx context.Context, chat string) error
	Typing(ctx context.Context, chat string, typing bool) error
	Forward(ctx context.Context, fromChat, id, toChat string) error
	DeleteForMe(ctx context.Context, chat, id string) error
	ChatAction(ctx context.Context, chat, action string) error
	Avatar(ctx context.Context, jid string, big bool) (string, error)
	ChatInfo(ctx context.Context, jid string) (model.Info, error)
}

// Evaler runs JS in the page (shell.Shell); it does nothing while hidden.
type Evaler interface{ Eval(js string) }

// UISink implements engine.Sink. It forwards events to the page and keeps the
// latest QR code and connection state for a page rebuilt after hiding.
type UISink struct {
	ev    Evaler
	mu    sync.Mutex
	qr    string
	qrImg string // PNG data URL of qr
	conn  string
	// connText explains a "stuck" connection
	connText string
}

func NewUISink(ev Evaler) *UISink { return &UISink{ev: ev, conn: "connecting"} }

func (s *UISink) Emit(name string, payload any) {
	s.mu.Lock()
	switch name {
	case "qr":
		if p, ok := payload.(map[string]string); ok {
			s.qr, s.qrImg = p["code"], ""
			if s.qr != "" {
				if png, err := qrcode.Encode(s.qr, qrcode.Medium, 264); err == nil {
					s.qrImg = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
				}
			}
			payload = map[string]string{"code": s.qr, "img": s.qrImg}
		}
	case "conn":
		if p, ok := payload.(map[string]string); ok {
			s.conn, s.connText = p["state"], p["text"]
		}
	case "paired", "loggedOut":
		s.qr, s.qrImg = "", ""
	}
	s.mu.Unlock()

	// encoding/json escapes <, >, & and U+2028/2029, so the result is safe
	// inside a JS expression.
	n, _ := json.Marshal(name)
	p, err := json.Marshal(payload)
	if err != nil {
		return
	}
	s.ev.Eval("window.slim&&window.slim.emit(" + string(n) + "," + string(p) + ")")
}

type API struct {
	eng  Engine
	st   *store.Store
	sink *UISink
}

func NewAPI(eng Engine, st *store.Store, sink *UISink) *API {
	return &API{eng: eng, st: st, sink: sink}
}

const pageSize = 50

func ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func (a *API) ListChats() ([]model.Chat, error) { return a.st.ListChats(500) }

// LoadMessages returns the page of messages before (beforeTS, beforeID);
// beforeTS 0 means the latest page.
func (a *API) LoadMessages(chat string, beforeTS int64, beforeID string) ([]model.Message, error) {
	return a.st.MessagesBefore(chat, beforeTS, beforeID, pageSize)
}

// Bound functions run on the WebView's UI thread, so anything that touches
// the network runs in the background; results reach the page as events
// ("msg", "status", "chat", "qr").

// SendText validates and queues a message. The page sees it through the
// "msg" event (pending), then "status" (sent, or -1 if sending failed).
func (a *API) SendText(chat, text, quotedID string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("empty message")
	}
	go func() {
		c, cancel := ctx()
		defer cancel()
		a.eng.SendText(c, chat, text, quotedID) // failures are stored and emitted by the engine
	}()
	return nil
}

func (a *API) MarkRead(chat string) error {
	go func() {
		c, cancel := ctx()
		defer cancel()
		if err := a.eng.MarkRead(c, chat); err != nil {
			log.Printf("bridge: mark read: %v", err)
		}
	}()
	return nil
}

// background runs a network action off the UI thread; a failure shows a toast.
func (a *API) background(what string, f func(context.Context) error) error {
	go func() {
		c, cancel := ctx()
		defer cancel()
		if err := f(c); err != nil {
			log.Printf("bridge: %s: %v", what, err)
			a.sink.Emit("toast", map[string]string{"text": "Could not " + what + ": " + err.Error()})
		}
	}()
	return nil
}

func (a *API) React(chat, id, emoji string) error {
	return a.background("react", func(c context.Context) error { return a.eng.React(c, chat, id, emoji) })
}

func (a *API) Edit(chat, id, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("empty message")
	}
	return a.background("edit", func(c context.Context) error { return a.eng.Edit(c, chat, id, text) })
}

func (a *API) Revoke(chat, id string) error {
	return a.background("delete", func(c context.Context) error { return a.eng.Revoke(c, chat, id) })
}

func (a *API) Vote(chat, pollID string, options []string) error {
	return a.background("vote", func(c context.Context) error { return a.eng.Vote(c, chat, pollID, options) })
}

// OpenLocation opens a location message on a map in the default browser.
// The URL is built from the stored coordinates, never taken from the page.
func (a *API) OpenLocation(chat, id string) error {
	u, err := a.eng.LocationURL(chat, id)
	if err != nil {
		return err
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}

// Watch and Typing are best effort: failures only go to the log.
func (a *API) Watch(chat string) error {
	go func() {
		c, cancel := ctx()
		defer cancel()
		if err := a.eng.Watch(c, chat); err != nil {
			log.Printf("bridge: watch: %v", err)
		}
	}()
	return nil
}

func (a *API) Typing(chat string, typing bool) error {
	go func() {
		c, cancel := ctx()
		defer cancel()
		if err := a.eng.Typing(c, chat, typing); err != nil {
			log.Printf("bridge: typing: %v", err)
		}
	}()
	return nil
}

// OpenURL opens a link from a message in the default browser. Only http and
// https links are opened, so a message can never start a program or open a
// local file.
func (a *API) OpenURL(raw string) error {
	if !safeURL(raw) {
		return errors.New("only web links can be opened")
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", raw).Start()
}

func safeURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && !strings.ContainsAny(raw, "\"\r\n")
}

func (a *API) Forward(fromChat, id, toChat string) error {
	return a.background("forward", func(c context.Context) error { return a.eng.Forward(c, fromChat, id, toChat) })
}

// ChatInfo loads the info screen's data in the background; it arrives as an
// "info" event.
func (a *API) ChatInfo(jid string) error {
	go func() {
		c, cancel := ctx()
		defer cancel()
		in, err := a.eng.ChatInfo(c, jid)
		if err != nil {
			log.Printf("bridge: info: %v", err)
		}
		a.sink.Emit("info", in)
	}()
	return nil
}

func (a *API) DeleteForMe(chat, id string) error {
	return a.background("delete", func(c context.Context) error { return a.eng.DeleteForMe(c, chat, id) })
}

func (a *API) ChatAction(chat, action string) error {
	return a.background("chat", func(c context.Context) error { return a.eng.ChatAction(c, chat, action) })
}

// Search finds up to 50 messages in a chat containing q, newest first.
func (a *API) Search(chat, q string) ([]model.Message, error) {
	return a.st.SearchMessages(chat, q, 50)
}

func (a *API) Pair() error {
	go func() {
		if err := a.eng.Pair(context.Background()); err != nil {
			log.Printf("bridge: pair: %v", err)
		}
	}()
	return nil
}

func (a *API) State() (map[string]any, error) {
	a.sink.mu.Lock()
	defer a.sink.mu.Unlock()
	return map[string]any{"conn": a.sink.conn, "connText": a.sink.connText, "paired": a.eng.Paired(), "qr": a.sink.qr, "qrImg": a.sink.qrImg}, nil
}

// Binds returns the functions exposed to JS.
func (a *API) Binds() map[string]any {
	return map[string]any{
		"api_ListChats":    a.ListChats,
		"api_LoadMessages": a.LoadMessages,
		"api_SendText":     a.SendText,
		"api_MarkRead":     a.MarkRead,
		"api_State":        a.State,
		"api_Pair":         a.Pair,
		"api_OpenMedia":    a.OpenMedia,
		"api_React":        a.React,
		"api_Edit":         a.Edit,
		"api_Revoke":       a.Revoke,
		"api_Vote":         a.Vote,
		"api_Watch":        a.Watch,
		"api_OpenURL":      a.OpenURL,
		"api_Forward":      a.Forward,
		"api_ChatInfo":     a.ChatInfo,
		"api_DeleteForMe":  a.DeleteForMe,
		"api_ChatAction":   a.ChatAction,
		"api_Search":       a.Search,
		"api_Typing":       a.Typing,
		"api_OpenLocation": a.OpenLocation,
	}
}
