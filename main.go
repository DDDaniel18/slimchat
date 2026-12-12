package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"slimchat/internal/shell"
)

//go:embed ui
var uiFiles embed.FS

var started = time.Now()

func main() {
	measure := flag.String("measure", "", "write ms from launch to UI ready into this file, then keep running")
	cycles := flag.Int("cycles", 0, "dev: show/hide the window this many times, then stay hidden")
	flag.Parse()

	sub, _ := fs.Sub(uiFiles, "ui")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go http.Serve(ln, http.FileServer(http.FS(sub)))
	url := "http://" + ln.Addr().String() + "/index.html"

	binds := map[string]any{
		"ready": func() {
			if *measure != "" {
				ms := time.Since(started).Milliseconds()
				_ = os.WriteFile(*measure, []byte(fmt.Sprint(ms)), 0o644)
			}
		},
	}
	sh := shell.New(url, binds)
	if *cycles > 0 {
		// Dev check for the memory gate: show/hide repeatedly, end hidden.
		go func() {
			time.Sleep(5 * time.Second)
			for i := 0; i < *cycles; i++ {
				sh.Hide()
				time.Sleep(3 * time.Second)
				sh.Show()
				time.Sleep(5 * time.Second)
			}
			sh.Hide()
		}()
	}
	sh.Run()
}
