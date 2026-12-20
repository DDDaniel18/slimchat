package opus

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// ebml builds an element: ID bytes + 8-byte size (or unknown) + body.
func ebml(id []byte, body []byte, unknown bool) []byte {
	out := append([]byte{}, id...)
	if unknown {
		out = append(out, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	} else {
		sz := make([]byte, 8)
		binary.BigEndian.PutUint64(sz, uint64(len(body)))
		sz[0] = 0x01
		out = append(out, sz...)
	}
	return append(out, body...)
}

func simpleBlock(pkt []byte) []byte {
	return ebml([]byte{0xA3}, append([]byte{0x81, 0, 0, 0x80}, pkt...), false)
}

func TestRemuxWebMToOgg(t *testing.T) {
	head := []byte("OpusHead\x01\x01\x38\x01\x80\xbb\x00\x00\x00\x00\x00")
	tracks := ebml([]byte{0x16, 0x54, 0xAE, 0x6B}, ebml([]byte{0xAE},
		append(ebml([]byte{0x86}, []byte("A_OPUS"), false), ebml([]byte{0x63, 0xA2}, head, false)...), false), false)
	// three 20 ms CELT packets (config 31 -> toc 0xF8) and one with 3 frames of 20 ms
	pkts := [][]byte{{0xF8, 1, 2}, {0xF8, 3}, {0xF8, 4, 5, 6}, {0xFB, 0x03, 9}}
	var cluster []byte
	for _, p := range pkts {
		cluster = append(cluster, simpleBlock(p)...)
	}
	file := append(ebml([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte{}, false),
		ebml([]byte{0x18, 0x53, 0x80, 0x67}, append(tracks, ebml([]byte{0x1F, 0x43, 0xB6, 0x75}, cluster, true)...), true)...)

	tr, err := ParseWebM(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Packets) != 4 || !bytes.Equal(tr.Head, head) {
		t.Fatalf("packets %d head %q", len(tr.Packets), tr.Head)
	}
	if d := tr.Duration(); d < 0.119 || d > 0.121 { // 3*20ms + 3*20ms
		t.Fatalf("duration %v", d)
	}
	var out bytes.Buffer
	if err := tr.WriteOgg(&out); err != nil {
		t.Fatal(err)
	}
	// walk the pages: OggS, valid CRC, last granule = pre-skip + samples
	b := out.Bytes()
	pages, last := 0, int64(0)
	for len(b) > 0 {
		if string(b[:4]) != "OggS" {
			t.Fatalf("page %d: no capture pattern", pages)
		}
		nseg := int(b[26])
		size := 27 + nseg
		for _, s := range b[27 : 27+nseg] {
			size += int(s)
		}
		pg := append([]byte{}, b[:size]...)
		want := binary.LittleEndian.Uint32(pg[22:])
		binary.LittleEndian.PutUint32(pg[22:], 0)
		if oggCRC(pg) != want {
			t.Fatalf("page %d: bad CRC", pages)
		}
		last = int64(binary.LittleEndian.Uint64(b[6:]))
		b = b[size:]
		pages++
	}
	if pages != 6 || last != 312+5760 {
		t.Fatalf("pages %d last granule %d", pages, last)
	}
}

func TestNotOpus(t *testing.T) {
	if _, err := ParseWebM([]byte("not a webm")); err == nil {
		t.Fatal("expected an error")
	}
}
