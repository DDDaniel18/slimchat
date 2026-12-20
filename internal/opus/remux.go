// Package opus repackages Opus audio recorded by the browser (WebM, from
// MediaRecorder) into Ogg, the container WhatsApp voice notes use. Packets
// are copied as they are: nothing is decoded or re-encoded.
package opus

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// EBML IDs (with their length-marker bits, as they appear in the file).
const (
	idEBML         = 0x1A45DFA3
	idSegment      = 0x18538067
	idCluster      = 0x1F43B675
	idTracks       = 0x1654AE6B
	idTrackEntry   = 0xAE
	idBlockGroup   = 0xA0
	idBlock        = 0xA1
	idSimpleBlock  = 0xA3
	idCodecID      = 0x86
	idCodecPrivate = 0x63A2
)

var masters = map[uint32]bool{idSegment: true, idCluster: true, idTracks: true, idTrackEntry: true, idBlockGroup: true}

var ErrNotOpus = errors.New("recording is not Opus audio in WebM")

type reader struct {
	b   []byte
	pos int
}

// vint reads an EBML variable-length integer; keepMarker keeps the length
// bit (IDs do, sizes do not). unknown reports an all-ones size.
func (r *reader) vint(keepMarker bool) (v uint64, unknown bool, err error) {
	if r.pos >= len(r.b) {
		return 0, false, io.EOF
	}
	first := r.b[r.pos]
	n := 1
	for mask := byte(0x80); n <= 8 && first&mask == 0; mask >>= 1 {
		n++
	}
	if n > 8 || r.pos+n > len(r.b) {
		return 0, false, io.ErrUnexpectedEOF
	}
	v = uint64(first)
	if !keepMarker {
		v &= uint64(0xFF >> n)
	}
	allOnes := v == uint64(0xFF>>n)
	for i := 1; i < n; i++ {
		v = v<<8 | uint64(r.b[r.pos+i])
		allOnes = allOnes && r.b[r.pos+i] == 0xFF
	}
	r.pos += n
	return v, !keepMarker && allOnes, nil
}

// Track is the Opus audio pulled out of a WebM file.
type Track struct {
	Head    []byte   // OpusHead (from CodecPrivate), may be nil
	Packets [][]byte // Opus packets in order
}

// ParseWebM extracts the Opus packets of the first track.
func ParseWebM(data []byte) (*Track, error) {
	r := &reader{b: data}
	t := &Track{}
	codec := ""
	for r.pos < len(r.b) {
		id, _, err := r.vint(true)
		if err != nil {
			break
		}
		size, unknown, err := r.vint(false)
		if err != nil {
			return nil, err
		}
		if masters[uint32(id)] {
			continue // descend: children follow directly (size may be unknown)
		}
		if unknown || r.pos+int(size) > len(r.b) {
			if uint32(id) == idSimpleBlock || uint32(id) == idBlock {
				size = uint64(len(r.b) - r.pos) // recording cut short: take what is there
			} else {
				return nil, fmt.Errorf("webm: bad size for element %x", id)
			}
		}
		body := r.b[r.pos : r.pos+int(size)]
		r.pos += int(size)
		switch uint32(id) {
		case idCodecID:
			if codec == "" {
				codec = string(body)
			}
		case idCodecPrivate:
			if t.Head == nil {
				t.Head = append([]byte(nil), body...)
			}
		case idSimpleBlock, idBlock:
			br := &reader{b: body}
			track, _, err := br.vint(false)
			if err != nil || track != 1 || br.pos+3 > len(body) {
				continue
			}
			flags := body[br.pos+2]
			if flags&0x06 != 0 {
				return nil, errors.New("webm: laced blocks are not supported")
			}
			if pkt := body[br.pos+3:]; len(pkt) > 0 {
				t.Packets = append(t.Packets, append([]byte(nil), pkt...))
			}
		}
	}
	if codec != "A_OPUS" || len(t.Packets) == 0 {
		return nil, ErrNotOpus
	}
	return t, nil
}

// samples is the length of an Opus packet in 48 kHz samples (RFC 6716 3.1).
func samples(pkt []byte) int {
	if len(pkt) == 0 {
		return 0
	}
	toc := pkt[0]
	cfg := int(toc >> 3)
	var tenthsMs int // frame size in 0.1 ms
	switch {
	case cfg < 12:
		tenthsMs = []int{100, 200, 400, 600}[cfg%4]
	case cfg < 16:
		tenthsMs = []int{100, 200}[cfg%2]
	default:
		tenthsMs = []int{25, 50, 100, 200}[cfg%4]
	}
	frames := 1
	switch toc & 3 {
	case 1, 2:
		frames = 2
	case 3:
		if len(pkt) < 2 {
			return 0
		}
		frames = int(pkt[1] & 0x3F)
	}
	return frames * tenthsMs * 48 / 10
}

// Duration returns the track length in seconds.
func (t *Track) Duration() float64 {
	n := 0
	for _, p := range t.Packets {
		n += samples(p)
	}
	return float64(n) / 48000
}

var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return
}()

func oggCRC(b []byte) uint32 {
	var c uint32
	for _, x := range b {
		c = c<<8 ^ crcTable[byte(c>>24)^x]
	}
	return c
}

// WriteOgg writes the track as an Ogg Opus file.
func (t *Track) WriteOgg(w io.Writer) error {
	head := t.Head
	if len(head) < 19 || string(head[:8]) != "OpusHead" {
		head = make([]byte, 19) // mono, 48 kHz, standard pre-skip
		copy(head, "OpusHead")
		head[8], head[9] = 1, 1
		binary.LittleEndian.PutUint16(head[10:], 312)
		binary.LittleEndian.PutUint32(head[12:], 48000)
	}
	vendor := "SlimChat"
	tags := make([]byte, 8+4+len(vendor)+4)
	copy(tags, "OpusTags")
	binary.LittleEndian.PutUint32(tags[8:], uint32(len(vendor)))
	copy(tags[12:], vendor)

	const serial = 0x534C494D // "SLIM"
	seq := uint32(0)
	page := func(pkt []byte, granule int64, flags byte) error {
		var segs []byte
		n := len(pkt)
		for n >= 255 {
			segs = append(segs, 255)
			n -= 255
		}
		segs = append(segs, byte(n))
		if len(segs) > 255 {
			return errors.New("ogg: packet too large")
		}
		var h bytes.Buffer
		h.WriteString("OggS")
		h.WriteByte(0)
		h.WriteByte(flags)
		binary.Write(&h, binary.LittleEndian, granule)
		binary.Write(&h, binary.LittleEndian, uint32(serial))
		binary.Write(&h, binary.LittleEndian, seq)
		binary.Write(&h, binary.LittleEndian, uint32(0)) // CRC, filled below
		h.WriteByte(byte(len(segs)))
		h.Write(segs)
		h.Write(pkt)
		b := h.Bytes()
		binary.LittleEndian.PutUint32(b[22:], oggCRC(b))
		seq++
		_, err := w.Write(b)
		return err
	}
	if err := page(head, 0, 0x02); err != nil { // beginning of stream
		return err
	}
	if err := page(tags, 0, 0); err != nil {
		return err
	}
	preSkip := int64(binary.LittleEndian.Uint16(head[10:]))
	granule := preSkip
	for i, p := range t.Packets {
		granule += int64(samples(p))
		flags := byte(0)
		if i == len(t.Packets)-1 {
			flags = 0x04 // end of stream
		}
		if err := page(p, granule, flags); err != nil {
			return err
		}
	}
	return nil
}
