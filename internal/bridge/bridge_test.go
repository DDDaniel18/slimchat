package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"slimchat/internal/model"
	"slimchat/internal/store"
)

func TestServerRejectsWithoutToken(t *testing.T) {
	base, err := NewServer(fstest.MapFS{"index.html": {Data: []byte("ok")}}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(base)
	if r, _ := http.Get("http://" + u.Host + "/index.html"); r.StatusCode != 404 {
		t.Fatalf("no token: status %d", r.StatusCode)
	}
	if r, _ := http.Get("http://" + u.Host + "/0000000000000000000000000000000/index.html"); r.StatusCode != 404 {
		t.Fatalf("wrong token: status %d", r.StatusCode)
	}
	if r, _ := http.Get(base + "index.html"); r.StatusCode != 200 {
		t.Fatalf("with token: status %d", r.StatusCode)
	}
}

func TestServerBindsLoopbackOnly(t *testing.T) {
	base, _ := NewServer(fstest.MapFS{}, nil, nil, nil)
	u, _ := url.Parse(base)
	if u.Hostname() != "127.0.0.1" || len(strings.Trim(u.Path, "/")) != 32 {
		t.Fatalf("base=%s", base)
	}
}

type fakeEval struct{ js []string }

func (f *fakeEval) Eval(js string) { f.js = append(f.js, js) }

func TestSinkJSONEscaping(t *testing.T) {
	ev := &fakeEval{}
	s := NewUISink(ev)
	text := "</script>\"'  <img src=x onerror=alert(1)>"
	s.Emit("msg", model.Message{Text: text})
	js := ev.js[0]
	if strings.Contains(js, "</script>") || strings.Contains(js, " ") {
		t.Fatalf("unescaped: %s", js)
	}
	const pre = `window.slim&&window.slim.emit("msg",`
	if !strings.HasPrefix(js, pre) || !strings.HasSuffix(js, ")") {
		t.Fatalf("shape: %s", js)
	}
	var got model.Message
	if err := json.Unmarshal([]byte(js[len(pre):len(js)-1]), &got); err != nil || got.Text != text {
		t.Fatalf("round trip: %q err=%v", got.Text, err)
	}
}

type fakeEngine struct {
	uploaded chan string
	sent     atomic.Int32
	media    string // file MediaFile returns
}

func (f *fakeEngine) React(ctx context.Context, chat, id, emoji string) error     { return nil }
func (f *fakeEngine) Edit(ctx context.Context, chat, id, text string) error       { return nil }
func (f *fakeEngine) Revoke(ctx context.Context, chat, id string) error           { return nil }
func (f *fakeEngine) Vote(ctx context.Context, chat, id string, o []string) error { return nil }
func (f *fakeEngine) LocationURL(chat, id string) (string, error)                 { return "", nil }
func (f *fakeEngine) SendFile(ctx context.Context, chat, path, name, caption string) error {
	b, _ := os.ReadFile(path)
	f.uploaded <- name + ":" + caption + ":" + string(b)
	return nil
}
func (f *fakeEngine) SendVoice(ctx context.Context, chat, path string) error { return nil }
func (f *fakeEngine) Watch(ctx context.Context, chat string) error           { return nil }
func (f *fakeEngine) Typing(ctx context.Context, chat string, on bool) error { return nil }
func (f *fakeEngine) Forward(ctx context.Context, a, b, c string) error      { return nil }
func (f *fakeEngine) Avatar(ctx context.Context, jid string, big bool) (string, error) {
	return "", errors.New("none")
}
func (f *fakeEngine) ChatInfo(ctx context.Context, jid string) (model.Info, error) {
	return model.Info{JID: jid}, nil
}
func (f *fakeEngine) DeleteForMe(ctx context.Context, chat, id string) error    { return nil }
func (f *fakeEngine) ChatAction(ctx context.Context, chat, action string) error { return nil }
func (f *fakeEngine) MediaFile(ctx context.Context, chat, id string) (string, string, error) {
	if f.media == "" || id != "m1" {
		return "", "", errors.New("no media")
	}
	return f.media, "audio/ogg; codecs=opus", nil
}

func (f *fakeEngine) sentCount() int32 { return f.sent.Load() }
func (f *fakeEngine) SendText(ctx context.Context, chat, text, quotedID string) (model.Message, error) {
	f.sent.Add(1)
	return model.Message{Text: text}, nil
}
func (f *fakeEngine) MarkRead(ctx context.Context, chat string) error { return nil }
func (f *fakeEngine) Pair(ctx context.Context) error                  { return nil }
func (f *fakeEngine) Paired() bool                                    { return true }

func newAPI(t *testing.T) (*API, *fakeEngine, *UISink) {
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	eng := &fakeEngine{}
	sink := NewUISink(&fakeEval{})
	return NewAPI(eng, st, sink), eng, sink
}

func TestSendTextRejectsBlank(t *testing.T) {
	api, eng, _ := newAPI(t)
	if err := api.SendText("c", " \n\t ", ""); err == nil {
		t.Fatal("blank text accepted")
	}
	if err := api.SendText("c", "hi", ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second) // sending happens in the background
	for eng.sentCount() != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := eng.sentCount(); n != 1 {
		t.Fatalf("sent=%d", n)
	}
}

func TestStateAfterHidden(t *testing.T) {
	api, _, sink := newAPI(t)
	sink.Emit("qr", map[string]string{"code": "2@abc"})
	sink.Emit("conn", map[string]string{"state": "online"})
	st, _ := api.State()
	if st["conn"] != "online" || st["qr"] != "2@abc" || st["paired"] != true {
		t.Fatalf("state=%v", st)
	}
}

func TestBindsNamesAll(t *testing.T) {
	api, _, _ := newAPI(t)
	b := api.Binds()
	for _, n := range []string{"api_ListChats", "api_LoadMessages", "api_SendText", "api_MarkRead", "api_State", "api_Pair"} {
		if b[n] == nil {
			t.Errorf("missing bind %s", n)
		}
	}
}

func TestQREventCarriesImage(t *testing.T) {
	ev := &fakeEval{}
	s := NewUISink(ev)
	s.Emit("qr", map[string]string{"code": "2@abc,def"})
	if !strings.Contains(ev.js[0], `"img":"data:image/png;base64,`) {
		t.Fatalf("no image: %.120s", ev.js[0])
	}
	s.Emit("qr", map[string]string{"code": ""}) // expired: no image
	if strings.Contains(ev.js[1], "data:image") {
		t.Fatalf("expired qr has image: %.120s", ev.js[1])
	}
}

// Review #2: bound functions run on the WebView UI thread; network work must
// not block them.
type slowEngine struct {
	fakeEngine
	release chan struct{}
}

func (s *slowEngine) SendText(ctx context.Context, chat, text, q string) (model.Message, error) {
	<-s.release
	return model.Message{}, nil
}
func (s *slowEngine) MarkRead(ctx context.Context, chat string) error { <-s.release; return nil }
func (s *slowEngine) Pair(ctx context.Context) error                  { <-s.release; return nil }

func TestBoundCallsDoNotBlock(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	eng := &slowEngine{release: make(chan struct{})}
	defer close(eng.release)
	api := NewAPI(eng, st, NewUISink(&fakeEval{}))
	done := make(chan struct{})
	go func() {
		api.SendText("c", "hi", "")
		api.MarkRead("c")
		api.Pair()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("bound calls blocked on the network")
	}
}

func TestOpenCommandNeverRunsPrograms(t *testing.T) {
	for _, p := range []string{`C:\m\a.exe`, `C:\m\a.JS`, `C:\m\a.lnk`, `C:\m\a.bat`, `C:\m\a.scr`, `C:\m\a.html`, `C:\m\a`} {
		if name, _ := openCommand(p); name != "explorer" {
			t.Errorf("%s opened with %s, want explorer /select", p, name)
		}
	}
	if name, _ := openCommand(`C:\m\a.PDF`); name != "rundll32" {
		t.Errorf("pdf: %s", name)
	}
}

func TestMediaHandlerServesRanges(t *testing.T) {
	p := t.TempDir() + "/a.ogg"
	os.WriteFile(p, []byte("0123456789"), 0o644)
	h := MediaHandler(&fakeEngine{media: p})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/media?chat=c&id=m1", nil)
	req.Header.Set("Range", "bytes=2-4")
	h.ServeHTTP(rec, req)
	if rec.Code != 206 || rec.Body.String() != "234" || rec.Header().Get("Content-Type") != "audio/ogg; codecs=opus" {
		t.Fatalf("code=%d body=%q type=%q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/media?chat=c&id=nope", nil))
	if rec.Code != 404 {
		t.Fatalf("missing media: %d", rec.Code)
	}
}

func TestUploadStreamsToEngine(t *testing.T) {
	eng := &fakeEngine{uploaded: make(chan string, 1)}
	h := UploadHandler(eng, t.TempDir(), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/upload?chat=c&name=..%2F..%2Fa.pdf&caption=%D7%A9%D7%9C%D7%95%D7%9D", strings.NewReader("PDFDATA")))
	if rec.Code != 202 {
		t.Fatalf("code %d", rec.Code)
	}
	if got := <-eng.uploaded; got != "a.pdf:שלום:PDFDATA" {
		t.Fatalf("engine got %q", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/upload?chat=c", nil))
	if rec.Code != 405 {
		t.Fatalf("GET: %d", rec.Code)
	}
}

func TestSafeURL(t *testing.T) {
	for _, u := range []string{"https://example.com/a?b=1", "http://x.co"} {
		if !safeURL(u) {
			t.Errorf("%s refused", u)
		}
	}
	for _, u := range []string{"file:///C:/Windows/System32/calc.exe", "javascript:alert(1)", "C:\\x.exe", "ms-settings:", "https://", "https://a.com/\"x"} {
		if safeURL(u) {
			t.Errorf("%s allowed", u)
		}
	}
}
