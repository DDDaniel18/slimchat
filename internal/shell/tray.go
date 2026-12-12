package shell

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"

	"fyne.io/systray"
)

func runTray(s *Shell) {
	systray.Run(func() {
		systray.SetIcon(trayIcon())
		systray.SetTooltip("SlimChat")
		systray.SetOnTapped(s.Show)
		open := systray.AddMenuItem("Open", "Open SlimChat")
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit", "Quit SlimChat")
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					s.Show()
				case <-quit.ClickedCh:
					s.Hide()
					systray.Quit()
					return
				}
			}
		}()
		s.Show()
	}, func() { os.Exit(0) })
}

// trayIcon draws a 32x32 green chat bubble and wraps the PNG in an ICO
// container (PNG-in-ICO is supported since Windows Vista).
func trayIcon() []byte {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	green := color.NRGBA{0x25, 0xD3, 0x66, 0xFF}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := float64(x)-15.5, float64(y)-14.5
			inCircle := dx*dx+dy*dy <= 13*13
			inTail := x >= 4 && x <= 10 && y >= 22 && y <= 30 && x-4 <= 30-y
			if inCircle || inTail {
				img.Set(x, y, green)
			}
		}
	}
	var p bytes.Buffer
	_ = png.Encode(&p, img)

	var ico bytes.Buffer
	binary.Write(&ico, binary.LittleEndian, []uint16{0, 1, 1}) // ICONDIR
	ico.Write([]byte{n, n, 0, 0})                              // w, h, colors, reserved
	binary.Write(&ico, binary.LittleEndian, []uint16{1, 32})   // planes, bpp
	binary.Write(&ico, binary.LittleEndian, []uint32{uint32(p.Len()), 22})
	ico.Write(p.Bytes())
	return ico.Bytes()
}
