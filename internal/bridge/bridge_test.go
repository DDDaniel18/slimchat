package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"slimchat/internal/model"
	"slimchat/internal/store"
)

func TestServerRejectsWithoutToken(t *testing.T) {
	base, err := NewServer(fstest.MapFS{"index.html": {Data: []byte("ok")}})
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
	base, _ := NewServer(fstest.MapFS{})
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

type fakeEngine struct{ sent, read int }

func (f *fakeEngine) SendText(ctx context.Context, chat, text, quotedID string) (model.Message, error) {
	f.sent++
	return model.Message{Text: text}, nil
}
func (f *fakeEngine) MarkRead(ctx context.Context, chat string) error { f.read++; return nil }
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
	if _, err := api.SendText("c", " \n\t ", ""); err == nil || eng.sent != 0 {
		t.Fatalf("err=%v sent=%d", err, eng.sent)
	}
	if _, err := api.SendText("c", "hi", ""); err != nil || eng.sent != 1 {
		t.Fatalf("err=%v sent=%d", err, eng.sent)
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
