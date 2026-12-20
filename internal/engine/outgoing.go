package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"runtime/debug"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"slimchat/internal/model"
	"slimchat/internal/opus"

	"image"
	_ "image/gif" // decoders for photos sent from the PC
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// MaxSendSize caps a sent file. WhatsApp accepts more for documents, but
// uploads stream through memory-friendly paths only up to a point.
const MaxSendSize = 100 << 20

var ErrTooBig = errors.New("file is larger than 100 MB")

// outgoing describes a file prepared for sending.
type outgoing struct {
	path   string // file to upload (a converted JPEG for non-JPEG photos)
	kind   string // image, video, audio, ptt (voice note), document
	secs   int
	mime   string
	name   string
	w, h   int
	thumb  []byte // small JPEG for photos
	sha256 []byte
	size   int64
}

// prepare inspects a file chosen for sending. Photos other than JPEG are
// re-encoded as JPEG (what WhatsApp's own clients send); MP4 goes as video,
// audio as audio, everything else as a document.
func prepare(path, name string) (*outgoing, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > MaxSendSize {
		return nil, ErrTooBig
	}
	head := make([]byte, 512)
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	n, _ := io.ReadFull(f, head)
	f.Close()
	sniffed := http.DetectContentType(head[:n])
	byExt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))

	o := &outgoing{path: path, name: name, mime: sniffed, size: st.Size()}
	switch {
	case strings.HasPrefix(sniffed, "image/") && sniffed != "image/webp" && sniffed != "image/svg+xml":
		if err := o.preparePhoto(); err != nil {
			o.kind, o.mime = "document", sniffed
		}
	case sniffed == "video/mp4" || strings.HasPrefix(byExt, "video/mp4"):
		o.kind, o.mime = "video", "video/mp4"
	case strings.HasPrefix(sniffed, "audio/") || strings.HasPrefix(byExt, "audio/"):
		o.kind = "audio"
		if strings.HasPrefix(byExt, "audio/") {
			o.mime = byExt
		}
	default:
		o.kind = "document"
		if byExt != "" {
			o.mime = byExt
		}
	}
	if o.sha256 == nil {
		if o.sha256, err = fileSHA256(o.path); err != nil {
			return nil, err
		}
	}
	return o, nil
}

func (o *outgoing) preparePhoto() error {
	f, err := os.Open(o.path)
	if err != nil {
		return err
	}
	img, format, err := image.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	o.kind, o.mime = "image", "image/jpeg"
	b := img.Bounds()
	o.w, o.h = b.Dx(), b.Dy()
	if format != "jpeg" {
		tmp, err := os.CreateTemp(filepath.Dir(o.path), "send-*.jpg")
		if err != nil {
			return err
		}
		err = jpeg.Encode(tmp, img, &jpeg.Options{Quality: 88})
		tmp.Close()
		if err != nil {
			os.Remove(tmp.Name())
			return err
		}
		os.Remove(o.path)
		o.path = tmp.Name()
		st, _ := os.Stat(o.path)
		o.size = st.Size()
		o.name = strings.TrimSuffix(o.name, filepath.Ext(o.name)) + ".jpg"
	}
	o.thumb = thumbnail(img, 72)
	return nil
}

// thumbnail scales img to fit max x max (box filter) and encodes a JPEG.
func thumbnail(img image.Image, max int) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil
	}
	tw, th := max, max
	if w > h {
		th = max * h / w
	} else {
		tw = max * w / h
	}
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	out := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		y0, y1 := b.Min.Y+y*h/th, b.Min.Y+(y+1)*h/th
		for x := 0; x < tw; x++ {
			x0, x1 := b.Min.X+x*w/tw, b.Min.X+(x+1)*w/tw
			var r, g, bl, n uint64
			step := 1 + (x1-x0)/8 // sample at most ~8x8 per output pixel
			for yy := y0; yy < y1; yy += step {
				for xx := x0; xx < x1; xx += step {
					cr, cg, cb, _ := img.At(xx, yy).RGBA()
					r, g, bl, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), n+1
				}
			}
			if n == 0 {
				continue
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r/n>>8), uint8(g/n>>8), uint8(bl/n>>8), 255
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 70}); err != nil {
		return nil
	}
	return buf.Bytes()
}

func fileSHA256(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// SendFile sends the file at path (a temp file the caller hands over; it is
// moved into the media cache) to chat, with an optional caption.
func (e *Engine) SendFile(ctx context.Context, chatJID, path, name, caption string) error {
	defer debug.FreeOSMemory() // decoding a photo is a short-lived big allocation
	if notAChat(chatJID) {
		os.Remove(path)
		return ErrBroadcast
	}
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		os.Remove(path)
		return errors.New("not linked")
	}
	to, err := types.ParseJID(chatJID)
	if err != nil {
		os.Remove(path)
		return err
	}
	o, err := prepare(path, name)
	if err != nil {
		os.Remove(path)
		return err
	}
	return e.sendOutgoing(ctx, cli, to, chatJID, o, caption)
}

// SendVoice sends a voice note recorded by the page (WebM Opus at path),
// repackaged as Ogg Opus like WhatsApp's own voice notes.
func (e *Engine) SendVoice(ctx context.Context, chatJID, path string) error {
	defer os.Remove(path)
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli == nil || cli.Store.ID == nil {
		return errors.New("not linked")
	}
	to, err := types.ParseJID(chatJID)
	if err != nil || notAChat(chatJID) {
		return ErrBroadcast
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	track, err := opus.ParseWebM(data)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "voice-*.ogg")
	if err != nil {
		return err
	}
	err = track.WriteOgg(f)
	f.Close()
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	st, _ := os.Stat(f.Name())
	sum, err := fileSHA256(f.Name())
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	o := &outgoing{path: f.Name(), kind: "ptt", mime: "audio/ogg; codecs=opus", name: "voice.ogg",
		secs: int(track.Duration() + 0.5), sha256: sum, size: st.Size()}
	return e.sendOutgoing(ctx, cli, to, chatJID, o, "")
}

func (e *Engine) sendOutgoing(ctx context.Context, cli *whatsmeow.Client, to types.JID, chatJID string, o *outgoing, caption string) error {

	// keep a copy in the media cache, named like downloaded files, so the
	// message shows from disk at once
	var cached string
	if e.media != nil {
		os.MkdirAll(e.media.dir, 0o755)
		ext := extFor(o.mime)
		if o.kind == "document" && filepath.Ext(o.name) != "" {
			ext = strings.ToLower(filepath.Ext(o.name))
		}
		cached = filepath.Join(e.media.dir, hex.EncodeToString(o.sha256)+ext)
		if err := os.Rename(o.path, cached); err == nil {
			o.path = cached
		}
	}
	defer func() {
		if o.path != cached {
			os.Remove(o.path)
		}
	}()

	m := model.Message{
		ID: cli.GenerateMessageID(), ChatJID: chatJID, SenderJID: cli.Store.ID.ToNonAD().String(),
		FromMe: true, TS: time.Now().Unix(), Kind: o.kind, Text: caption, Status: model.StatusPending,
	}
	info := MediaInfo{Mime: o.mime, W: o.w, H: o.h, Secs: o.secs, Size: uint64(o.size), Thumb: thumbURL(o.thumb)}
	if o.kind == "document" {
		info.Name = o.name
	}
	if b, err := json.Marshal(info); err == nil {
		m.Extra = string(b)
	}
	stub := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileSHA256: o.sha256, DirectPath: proto.String("pending")}}
	m.Media, _ = proto.Marshal(stub)
	e.storeMessage(m, false, to.Server == types.GroupServer)

	fail := func(err error) error {
		log.Printf("engine: send file: %v", err)
		e.markFailed(chatJID, m.ID)
		return err
	}
	mediaType := map[string]whatsmeow.MediaType{
		"image": whatsmeow.MediaImage, "video": whatsmeow.MediaVideo,
		"audio": whatsmeow.MediaAudio, "ptt": whatsmeow.MediaAudio, "document": whatsmeow.MediaDocument,
	}[o.kind]
	f, err := os.Open(o.path)
	if err != nil {
		return fail(err)
	}
	up, err := cli.UploadReader(ctx, f, nil, mediaType)
	f.Close()
	if err != nil {
		return fail(err)
	}

	msg := &waE2E.Message{}
	switch o.kind {
	case "image":
		msg.ImageMessage = &waE2E.ImageMessage{Caption: optional(caption), Mimetype: proto.String(o.mime),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength), JPEGThumbnail: o.thumb,
			Width: proto.Uint32(uint32(o.w)), Height: proto.Uint32(uint32(o.h))}
	case "video":
		msg.VideoMessage = &waE2E.VideoMessage{Caption: optional(caption), Mimetype: proto.String(o.mime),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength)}
	case "audio", "ptt":
		msg.AudioMessage = &waE2E.AudioMessage{Mimetype: proto.String(o.mime), PTT: proto.Bool(o.kind == "ptt"), Seconds: proto.Uint32(uint32(o.secs)),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength)}
	default:
		msg.DocumentMessage = &waE2E.DocumentMessage{Caption: optional(caption), Mimetype: proto.String(o.mime),
			FileName: proto.String(o.name), Title: proto.String(o.name),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: proto.Uint64(up.FileLength)}
	}
	if _, err := cli.SendMessage(ctx, to, msg, whatsmeow.SendRequestExtra{ID: m.ID}); err != nil {
		return fail(err)
	}
	if b, err := proto.Marshal(msg); err == nil {
		e.st.SetMedia(chatJID, m.ID, b)
	}
	e.st.SetStatus(chatJID, m.ID, model.StatusSent)
	e.sink.Emit("status", map[string]any{"chat": chatJID, "id": m.ID, "status": model.StatusSent})
	return nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
