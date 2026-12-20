package engine

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestMediaCacheDownloadsOnce(t *testing.T) {
	var calls atomic.Int32
	c := &mediaCache{dir: t.TempDir(), download: func(ctx context.Context, d whatsmeow.DownloadableMessage, f whatsmeow.File) error {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		_, err := f.Write([]byte("OggS..."))
		return err
	}}
	blob, _ := proto.Marshal(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{
		DirectPath: proto.String("/x"), FileSHA256: []byte{0xab, 0xcd},
	}})
	var wg sync.WaitGroup
	paths := make([]string, 4)
	for i := range paths {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p, err := c.path(context.Background(), blob, "audio/ogg; codecs=opus", "")
			if err != nil {
				t.Error(err)
			}
			paths[i] = p
		}(i)
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("downloaded %d times, want 1", calls.Load())
	}
	b, _ := os.ReadFile(paths[0])
	if string(b) != "OggS..." || paths[0] != paths[3] || !strings.HasSuffix(paths[0], "abcd.ogg") {
		t.Fatalf("path %q content %q", paths[0], b)
	}
	if _, err := c.path(context.Background(), nil, "", ""); err != ErrNoMedia {
		t.Fatalf("empty blob: %v", err)
	}
}

func TestMediaCacheKeepsDocumentExtension(t *testing.T) {
	c := &mediaCache{dir: t.TempDir(), download: func(ctx context.Context, d whatsmeow.DownloadableMessage, f whatsmeow.File) error {
		_, err := f.Write([]byte("x"))
		return err
	}}
	blob, _ := proto.Marshal(&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		DirectPath: proto.String("/x"), FileSHA256: []byte{1},
	}})
	p, err := c.path(context.Background(), blob, "application/octet-stream", "Report.DOCX")
	if err != nil || p[len(p)-5:] != ".docx" {
		t.Fatalf("p=%q err=%v", p, err)
	}
}
