package bridge

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// MediaHandler serves a message's file: GET media?chat=<jid>&id=<msg id>.
// The file is downloaded on first request; http.ServeContent handles Range,
// so audio and video can seek.
func MediaHandler(eng Engine) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		path, mimeType, err := eng.MediaFile(ctx, r.URL.Query().Get("chat"), r.URL.Query().Get("id"))
		if err != nil {
			log.Printf("bridge: media: %v", err)
			http.Error(w, "unavailable", http.StatusNotFound)
			return
		}
		f, err := os.Open(path)
		if err != nil {
			http.Error(w, "unavailable", http.StatusNotFound)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			http.Error(w, "unavailable", http.StatusNotFound)
			return
		}
		if mimeType != "" {
			w.Header().Set("Content-Type", mimeType)
		}
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", st.ModTime(), f)
	})
}

// safeToOpen lists file types opened directly with their default app.
// Anything else (programs, scripts, shortcuts...) is only shown in its
// folder, so a file from a stranger never runs on a click.
var safeToOpen = map[string]bool{
	".pdf": true, ".txt": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true,
	".ppt": true, ".pptx": true, ".odt": true, ".ods": true, ".csv": true, ".rtf": true,
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true,
	".mp4": true, ".mov": true, ".mkv": true, ".mp3": true, ".m4a": true, ".ogg": true, ".wav": true,
	".zip": true,
}

// openCommand returns how to open path: with its default app if the type is
// safe, otherwise by selecting it in Explorer.
func openCommand(path string) (string, []string) {
	if safeToOpen[strings.ToLower(filepath.Ext(path))] {
		return "rundll32", []string{"url.dll,FileProtocolHandler", path}
	}
	return "explorer", []string{"/select," + path}
}

// markFromInternet tags a file with the Mark of the Web, so Office opens it
// in Protected View and SmartScreen checks it like a browser download.
func markFromInternet(path string) {
	_ = os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644)
}

// OpenMedia downloads a message's file if needed and opens it (see openCommand).
func (a *API) OpenMedia(chat, id string) error {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		path, _, err := a.eng.MediaFile(ctx, chat, id)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("bridge: open media: %v", err)
			}
			a.sink.Emit("toast", map[string]string{"text": "Could not download the file"})
			return
		}
		markFromInternet(path)
		name, args := openCommand(path)
		if err := exec.Command(name, args...).Start(); err != nil {
			log.Printf("bridge: open media: %v", err)
		}
	}()
	return nil
}

// UploadHandler receives a file to send: POST upload?chat=&name=&caption=
// with the raw file as the body. The body streams to a temp file (never
// whole in memory); sending continues in the background and the page sees
// the message through the usual "msg" and "status" events.
func UploadHandler(eng Engine, tmpDir string, sink *UISink) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		chat, name, caption := q.Get("chat"), filepath.Base(q.Get("name")), q.Get("caption")
		if chat == "" {
			http.Error(w, "no chat", http.StatusBadRequest)
			return
		}
		os.MkdirAll(tmpDir, 0o755)
		f, err := os.CreateTemp(tmpDir, "upload-*")
		if err != nil {
			http.Error(w, "cannot store", http.StatusInternalServerError)
			return
		}
		n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxUpload+1))
		f.Close()
		if err != nil || n > maxUpload {
			os.Remove(f.Name())
			http.Error(w, "file too large (max 100 MB)", http.StatusRequestEntityTooLarge)
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			send := func() error { return eng.SendFile(ctx, chat, f.Name(), name, caption) }
			if q.Get("voice") == "1" {
				name = "voice note"
				send = func() error { return eng.SendVoice(ctx, chat, f.Name()) }
			}
			if err := send(); err != nil {
				log.Printf("bridge: send file: %v", err)
				if sink != nil {
					sink.Emit("toast", map[string]string{"text": "Could not send " + name + ": " + err.Error()})
				}
			}
		}()
		w.WriteHeader(http.StatusAccepted)
	})
}

const maxUpload = 100 << 20

// AvatarHandler serves profile pictures: GET avatar?jid=<jid>[&big=1].
// 404 means no picture (the page then shows initials).
func AvatarHandler(eng Engine) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		path, err := eng.Avatar(ctx, r.URL.Query().Get("jid"), r.URL.Query().Get("big") == "1")
		if err != nil {
			w.Header().Set("Cache-Control", "private, max-age=3600")
			http.Error(w, "no picture", http.StatusNotFound)
			return
		}
		f, err := os.Open(path)
		if err != nil {
			http.Error(w, "no picture", http.StatusNotFound)
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", st.ModTime(), f)
	})
}
