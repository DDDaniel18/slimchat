package engine

import (
	"context"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
)

func TestAvatarCacheFetchesOnceAndRemembersNone(t *testing.T) {
	var lookups atomic.Int32
	c := newAvatarCache(t.TempDir())
	c.fetch = func(ctx context.Context, j types.JID, big bool) (string, error) {
		lookups.Add(1)
		if j.User == "none" {
			return "", ErrNoAvatar
		}
		return "https://pps/x", nil
	}
	c.get = func(ctx context.Context, url string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("JPEG")), nil
	}
	who := types.NewJID("972500000001", types.DefaultUserServer)
	for i := 0; i < 3; i++ {
		p, err := c.path(context.Background(), who, false)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != "JPEG" {
			t.Fatalf("content %q", b)
		}
	}
	nobody := types.NewJID("none", types.DefaultUserServer)
	for i := 0; i < 3; i++ {
		if _, err := c.path(context.Background(), nobody, false); err != ErrNoAvatar {
			t.Fatalf("err %v", err)
		}
	}
	if lookups.Load() != 2 {
		t.Fatalf("lookups %d, want 2 (one each, then cached)", lookups.Load())
	}
	// a stale picture is looked up again
	p := c.file(who.String(), false)
	old := time.Now().Add(-4 * 24 * time.Hour)
	os.Chtimes(p, old, old)
	c.path(context.Background(), who, false)
	if lookups.Load() != 3 {
		t.Fatalf("stale picture not refreshed: %d lookups", lookups.Load())
	}
}
