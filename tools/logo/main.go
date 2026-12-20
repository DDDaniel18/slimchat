// Command logo draws the SlimChat logo (a chat bubble with a lightning bolt
// cut out, on a violet-to-cyan rounded square) and writes the PNG and ICO
// files the app and README use. Run: go run ./tools/logo
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
)

type pt struct{ x, y float64 }

// Shapes in unit coordinates (0..1), shared with assets/logo.svg.
var (
	bubbleC = pt{0.5, 0.46}
	bubbleR = 0.31
	tail    = []pt{{0.25, 0.62}, {0.19, 0.83}, {0.42, 0.74}}
	bolt    = []pt{{0.565, 0.235}, {0.37, 0.505}, {0.485, 0.505}, {0.435, 0.705}, {0.635, 0.425}, {0.52, 0.425}}
	c1      = color.NRGBA{0x7C, 0x4D, 0xFF, 0xFF} // violet, top-left
	c2      = color.NRGBA{0x00, 0xC6, 0xFF, 0xFF} // cyan, bottom-right
)

func inPoly(p pt, poly []pt) bool {
	in := false
	for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
		a, b := poly[i], poly[j]
		if (a.y > p.y) != (b.y > p.y) && p.x < (b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

func inRoundRect(p pt, r float64) bool {
	cx := math.Max(r, math.Min(1-r, p.x))
	cy := math.Max(r, math.Min(1-r, p.y))
	return math.Hypot(p.x-cx, p.y-cy) <= r
}

func lerp(a, b uint8, t float64) float64 { return float64(a) + (float64(b)-float64(a))*t }

// sample returns the colour at p, or ok=false outside the icon.
func sample(p pt) (r, g, b float64, ok bool) {
	if !inRoundRect(p, 0.23) {
		return 0, 0, 0, false
	}
	t := math.Max(0, math.Min(1, (p.x+p.y)/2))
	r, g, b = lerp(c1.R, c2.R, t), lerp(c1.G, c2.G, t), lerp(c1.B, c2.B, t)
	inBubble := math.Hypot(p.x-bubbleC.x, p.y-bubbleC.y) <= bubbleR || inPoly(p, tail)
	if inBubble && !inPoly(p, bolt) {
		return 255, 255, 255, true
	}
	return r, g, b, true
}

func render(n int) *image.NRGBA {
	const ss = 6 // supersampling per axis
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					p := pt{(float64(x) + (float64(sx)+0.5)/ss) / float64(n), (float64(y) + (float64(sy)+0.5)/ss) / float64(n)}
					if cr, cg, cb, ok := sample(p); ok {
						r, g, b, a = r+cr, g+cg, b+cb, a+1
					}
				}
			}
			if a > 0 {
				img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a * 255 / (ss * ss))})
			}
		}
	}
	return img
}

func pngBytes(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

// ico packs PNG images into an ICO file (PNG entries: Windows Vista+).
func ico(sizes []int) []byte {
	var pngs [][]byte
	for _, s := range sizes {
		pngs = append(pngs, pngBytes(render(s)))
	}
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for i, s := range sizes {
		d := uint8(s)
		if s >= 256 {
			d = 0
		}
		buf.Write([]byte{d, d, 0, 0})
		binary.Write(&buf, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&buf, binary.LittleEndian, [2]uint32{uint32(len(pngs[i])), uint32(off)})
		off += len(pngs[i])
	}
	for _, p := range pngs {
		buf.Write(p)
	}
	return buf.Bytes()
}

func main() {
	must := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	must(os.WriteFile("assets/logo-256.png", pngBytes(render(256)), 0o644))
	must(os.WriteFile("assets/logo.ico", ico([]int{16, 20, 24, 32, 40, 48, 64, 256}), 0o644))
	must(os.WriteFile("internal/shell/tray.ico", ico([]int{16, 20, 24, 32, 40, 48}), 0o644))
}
