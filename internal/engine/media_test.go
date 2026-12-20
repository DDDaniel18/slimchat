package engine

import (
	"context"
	"go.mau.fi/whatsmeow/types"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"slimchat/internal/model"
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

func TestForwardContent(t *testing.T) {
	txt, err := forwardContent(model.Message{Kind: "text", Text: "hi"}, nil)
	if err != nil || txt.GetExtendedTextMessage().GetText() != "hi" || !txt.GetExtendedTextMessage().GetContextInfo().GetIsForwarded() {
		t.Fatalf("text: %v %v", txt, err)
	}
	blob, _ := proto.Marshal(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/v/x"), MediaKey: []byte{1}, Caption: proto.String("c")}})
	img, err := forwardContent(model.Message{Kind: "image"}, blob)
	if err != nil || !img.GetImageMessage().GetContextInfo().GetIsForwarded() || img.GetImageMessage().GetDirectPath() != "/v/x" {
		t.Fatalf("image: %v %v", img, err)
	}
	pending, _ := proto.Marshal(&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{DirectPath: proto.String("pending")}})
	for _, c := range []struct {
		m    model.Message
		blob []byte
	}{{model.Message{Kind: "image"}, pending}, {model.Message{Kind: "poll"}, nil}, {model.Message{Kind: "text", Revoked: true}, nil}} {
		if _, err := forwardContent(c.m, c.blob); err != ErrCannotForward {
			t.Errorf("%+v: err %v", c.m, err)
		}
	}
}

func TestDeleteForMePatch(t *testing.T) {
	g := types.NewJID("123", types.GroupServer)
	who := types.NewJID("972500000002", types.DefaultUserServer)
	p := deleteForMePatch(g, who, "ID1", false, 99)
	idx := p.Mutations[0].Index
	if strings.Join(idx, ",") != "deleteMessageForMe,123@g.us,ID1,0,972500000002@s.whatsapp.net" {
		t.Fatalf("index %v", idx)
	}
	if p.Mutations[0].Value.GetDeleteMessageForMeAction().GetMessageTimestamp() != 99 {
		t.Fatal("timestamp")
	}
	if mine := deleteForMePatch(g, who, "ID1", true, 1).Mutations[0].Index; mine[3] != "1" || mine[4] != "0" {
		t.Fatalf("own %v", mine)
	}
}
