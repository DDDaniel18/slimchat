package engine

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// ErrNoMedia: the message has no stored media (an old placeholder row).
var ErrNoMedia = errors.New("no media stored for this message")

// mediaCache downloads message files once, into dir, named by the file's
// SHA-256 so forwarded copies share one file. Files stream to disk and never
// sit whole in memory.
type mediaCache struct {
	dir      string
	download func(ctx context.Context, msg whatsmeow.DownloadableMessage, f whatsmeow.File) error

	mu       sync.Mutex
	inflight map[string]chan struct{}
}

// extFor picks a file extension for a MIME type ("audio/ogg; codecs=opus" -> .ogg).
func extFor(mimeType string) string {
	base, _, _ := strings.Cut(mimeType, ";")
	base = strings.TrimSpace(base)
	switch base {
	case "audio/ogg":
		return ".ogg"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "video/mp4":
		return ".mp4"
	case "audio/mp4":
		return ".m4a"
	case "audio/mpeg":
		return ".mp3"
	case "application/pdf":
		return ".pdf"
	}
	if exts, _ := mime.ExtensionsByType(base); len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

// path returns the cached file for blob, downloading it first if needed.
// name, when set (documents), keeps the file's real extension.
func (c *mediaCache) path(ctx context.Context, blob []byte, mimeType, name string) (string, error) {
	if len(blob) == 0 {
		return "", ErrNoMedia
	}
	var msg waE2E.Message
	if err := proto.Unmarshal(blob, &msg); err != nil {
		return "", err
	}
	d := downloadable(&msg)
	if d == nil || len(d.GetFileSHA256()) == 0 {
		return "", ErrNoMedia
	}
	ext := extFor(mimeType)
	if e := filepath.Ext(name); e != "" && len(e) <= 8 {
		ext = strings.ToLower(e)
	}
	final := filepath.Join(c.dir, hex.EncodeToString(d.GetFileSHA256())+ext)

	for {
		if _, err := os.Stat(final); err == nil {
			return final, nil
		}
		c.mu.Lock()
		if c.inflight == nil {
			c.inflight = map[string]chan struct{}{}
		}
		wait, busy := c.inflight[final]
		if !busy {
			done := make(chan struct{})
			c.inflight[final] = done
			c.mu.Unlock()
			err := c.fetch(ctx, d, final)
			c.mu.Lock()
			delete(c.inflight, final)
			c.mu.Unlock()
			close(done)
			if err != nil {
				return "", err
			}
			return final, nil
		}
		c.mu.Unlock()
		select { // someone else is downloading it: wait, then look again
		case <-wait:
			if _, err := os.Stat(final); err != nil {
				return "", fmt.Errorf("download failed")
			}
			return final, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func (c *mediaCache) fetch(ctx context.Context, d whatsmeow.DownloadableMessage, final string) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.dir, "dl-*.part")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = c.download(ctx, d, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// SetMediaDir sets where downloaded files are kept.
func (e *Engine) SetMediaDir(dir string) {
	e.media = &mediaCache{dir: dir, download: func(ctx context.Context, d whatsmeow.DownloadableMessage, f whatsmeow.File) error {
		e.mu.Lock()
		cli := e.cli
		e.mu.Unlock()
		if cli == nil {
			return errors.New("not connected")
		}
		return cli.DownloadToFile(ctx, d, f)
	}}
}

// MediaFile returns the local file of a message's media, downloading it on
// first use, and its MIME type.
func (e *Engine) MediaFile(ctx context.Context, chat, id string) (string, string, error) {
	if e.media == nil {
		return "", "", ErrNoMedia
	}
	m, err := e.st.Message(chat, id)
	if err != nil {
		return "", "", err
	}
	blob, err := e.st.MediaBlob(chat, id)
	if err != nil {
		return "", "", err
	}
	var info MediaInfo
	json.Unmarshal([]byte(m.Extra), &info)
	p, err := e.media.path(ctx, blob, info.Mime, info.Name)
	return p, info.Mime, err
}
