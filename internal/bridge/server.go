package bridge

import (
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"net"
	"net/http"
)

// NewServer serves uiFS on a random loopback port under a random 32-hex
// token path, so other local programs and web pages cannot reach it by
// guessing. It returns the base URL ("http://127.0.0.1:port/<token>/").
func NewServer(uiFS fs.FS, media, upload, avatar http.Handler) (string, error) {
	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		return "", err
	}
	prefix := "/" + hex.EncodeToString(tok) + "/"

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	mux := http.NewServeMux()
	files := http.StripPrefix(prefix, http.FileServer(http.FS(uiFS)))
	mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'")
		files.ServeHTTP(w, r)
	})
	if media != nil {
		mux.Handle(prefix+"media", media)
	}
	if avatar != nil {
		mux.Handle(prefix+"avatar", avatar)
	}
	if upload != nil {
		mux.Handle(prefix+"upload", upload)
	}
	go http.Serve(ln, mux)
	return "http://" + ln.Addr().String() + prefix, nil
}
