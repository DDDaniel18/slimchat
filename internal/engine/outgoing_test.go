package engine

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPreparePNGBecomesJPEGPhoto(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "shot.png")
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(5, 5, color.RGBA{255, 0, 0, 255})
	f, _ := os.Create(p)
	png.Encode(f, img)
	f.Close()

	o, err := prepare(p, "shot.png")
	if err != nil {
		t.Fatal(err)
	}
	if o.kind != "image" || o.mime != "image/jpeg" || o.w != 400 || o.h != 200 || o.name != "shot.jpg" || filepath.Ext(o.path) != ".jpg" {
		t.Fatalf("%+v", o)
	}
	if len(o.thumb) < 100 || o.thumb[0] != 0xFF || o.thumb[1] != 0xD8 {
		t.Fatalf("thumb %d bytes", len(o.thumb))
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("the original upload temp file should be replaced by the JPEG")
	}
	if len(o.sha256) != 32 {
		t.Fatal("sha256 missing")
	}
}

func TestPrepareDocumentsAndLimits(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "up")
	os.WriteFile(p, []byte("%PDF-1.7 hello"), 0o644)
	o, err := prepare(p, "דוח.pdf")
	if err != nil || o.kind != "document" || o.mime != "application/pdf" || o.name != "דוח.pdf" {
		t.Fatalf("%+v %v", o, err)
	}
	big := filepath.Join(dir, "big")
	f, _ := os.Create(big)
	f.Truncate(MaxSendSize + 1)
	f.Close()
	if _, err := prepare(big, "big.bin"); err != ErrTooBig {
		t.Fatalf("big file: %v", err)
	}
}
