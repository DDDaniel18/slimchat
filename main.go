package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	waLog "go.mau.fi/whatsmeow/util/log"

	"slimchat/internal/bridge"
	"slimchat/internal/engine"
	"slimchat/internal/instance"
	"slimchat/internal/model"
	"slimchat/internal/shell"
	"slimchat/internal/store"
)

//go:embed ui/*.html ui/*.css ui/*.js ui/lib
var uiFiles embed.FS

var started = time.Now()

func main() {
	measure := flag.String("measure", "", "write ms from launch to UI ready into this file, then keep running")
	cycles := flag.Int("cycles", 0, "dev: show/hide the window this many times, then stay hidden")
	demo := flag.Bool("demo", false, "dev: sample chats in a throwaway database, no WhatsApp connection")
	flag.Parse()

	// Keep the Go heap small: GC harder as it nears 48MB (a soft target, not
	// a hard cap), so whatsmeow's bursts (history sync) don't linger.
	debug.SetMemoryLimit(48 << 20)

	// One instance only: two would fight over the same WhatsApp session.
	// Demo mode has its own database and profile, so it may run alongside.
	var showRequests <-chan struct{}
	if !*demo {
		inst, err := instance.Acquire("SlimChat-single-instance")
		if err != nil {
			log.Fatal(err)
		}
		if !inst.Primary {
			inst.SignalShow() // bring the running copy's window up instead
			return
		}
		showRequests = inst.Show
	}

	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "SlimChat")
	if err := os.MkdirAll(filepath.Join(dir, "media"), 0o755); err != nil {
		log.Fatal(err)
	}
	logPath := filepath.Join(dir, "slimchat.log")
	rotateLog(logPath, 2<<20)
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		log.SetOutput(f)
		os.Stdout = f // whatsmeow's logger prints to stdout; a windowsgui exe has none
		engine.Logger = waLog.Stdout("wa", "WARN", false)
	}

	var st *store.Store
	var err error
	if *demo {
		st, err = openDemo()
	} else {
		st, err = store.Open(filepath.Join(dir, "slimchat.db"))
	}
	if err != nil {
		log.Fatal(err)
	}

	sub, _ := fs.Sub(uiFiles, "ui")
	var eng bridge.Engine // set below; the media route only runs once the page asks
	media := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridge.MediaHandler(eng).ServeHTTP(w, r)
	})
	var sink *bridge.UISink // set below, like eng
	upload := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridge.UploadHandler(eng, filepath.Join(dir, "media", "tmp"), sink).ServeHTTP(w, r)
	})
	avatar := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridge.AvatarHandler(eng).ServeHTTP(w, r)
	})
	base, err := bridge.NewServer(sub, media, upload, avatar)
	if err != nil {
		log.Fatal(err)
	}

	binds := map[string]any{} // filled below; bound when the window is created
	sh := shell.New(base+"index.html", binds)
	if *demo {
		sh.SetDataPath(filepath.Join(os.TempDir(), "slimchat-demo-webview"))
		sh.SetTitle("SlimChat demo")
	}
	sink = bridge.NewUISink(sh)
	if *demo {
		eng = &demoEngine{st: st, sink: sink, notify: sh.Notify}
		sink.Emit("conn", map[string]string{"state": "online"})
	} else {
		real, err := engine.New(st, sink)
		if err != nil {
			log.Fatal(err)
		}
		real.SetMediaDir(filepath.Join(dir, "media"))
		real.SetProfileDir(filepath.Join(dir, "avatars"))
		real.OnIncoming = func(c model.Chat, m model.Message) {
			title := c.Name
			body := engine.Preview(m)
			if c.IsGroup && m.SenderName != "" {
				body = m.SenderName + ": " + body
			}
			if title == "" {
				title = "SlimChat"
			}
			sh.Notify(title, body)
		}
		eng = real
		sh.OnShow(func() { real.SetActive(true) })
		sh.OnHide(func() { real.SetActive(false) })
		go func() {
			if err := real.Start(context.Background()); err != nil {
				log.Printf("engine start: %v", err)
			}
		}()
	}
	api := bridge.NewAPI(eng, st, sink)
	for k, v := range api.Binds() {
		binds[k] = v
	}
	binds["ready"] = func() {
		if *measure != "" {
			ms := time.Since(started).Milliseconds()
			_ = os.WriteFile(*measure, []byte(fmt.Sprint(ms)), 0o644)
		}
	}

	if *cycles > 0 {
		// Dev check for the memory gate: show/hide repeatedly, end hidden.
		go func() {
			time.Sleep(5 * time.Second)
			for i := 0; i < *cycles; i++ {
				sh.Hide()
				time.Sleep(3 * time.Second)
				sh.Show()
				time.Sleep(5 * time.Second)
			}
			sh.Hide()
		}()
	}
	go func() {
		for range showRequests {
			sh.Show()
		}
	}()
	sh.Run()
}

// rotateLog keeps the log small: past max bytes it becomes slimchat.log.old
// (replacing the previous one) and a new log starts.
func rotateLog(path string, max int64) {
	if st, err := os.Stat(path); err == nil && st.Size() > max {
		os.Remove(path + ".old")
		os.Rename(path, path+".old")
	}
}
