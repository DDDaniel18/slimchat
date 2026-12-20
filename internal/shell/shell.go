// Package shell owns the WebView2 window. The window is created on Show and
// fully destroyed on Hide so the WebView2 browser processes exit and release
// their memory; only the Go process keeps running in the tray.
package shell

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// Browser arguments that trim WebView2 memory. Applied once per process via
// the environment variable WebView2 reads at environment creation.
// --disable-gpu: a chat window doesn't need GPU compositing, and the GPU
// process alone cost ~50MB (measured: demo total 139MB -> 76MB).
const browserArgs = "--disable-features=msSmartScreenProtection,msEdgeEnhanceTextContrast " +
	"--disable-background-networking --renderer-process-limit=1 --disable-gpu-shader-disk-cache --disable-gpu"

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
)

type Shell struct {
	url      string
	binds    map[string]any
	dataPath string
	title    string

	mu     sync.Mutex
	wv     webview2.WebView // nil while hidden
	onShow []func()
	onHide []func()
}

// New prepares a shell; nothing is created until Show.
func New(url string, binds map[string]any) *Shell {
	args := browserArgs
	if dev := os.Getenv("SLIMCHAT_BROWSER_ARGS"); dev != "" { // dev: try other flags
		args = dev
	}
	os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", args)
	return &Shell{
		url:      url,
		binds:    binds,
		dataPath: filepath.Join(os.Getenv("LOCALAPPDATA"), "SlimChat", "webview"),
		title:    "SlimChat",
	}
}

// SetDataPath overrides where WebView2 keeps its profile (dev: demo mode uses
// its own so it never shares browser processes with a real instance).
func (s *Shell) SetDataPath(p string) { s.dataPath = p }

// SetTitle sets the window title (dev: demo mode is "SlimChat demo" so the dev
// tools can never drive the real window).
func (s *Shell) SetTitle(t string) { s.title = t }

// OnShow registers a callback run after the window is (re)created.
func (s *Shell) OnShow(f func()) {
	s.mu.Lock()
	s.onShow = append(s.onShow, f)
	s.mu.Unlock()
}

// OnHide registers a callback run after the window is destroyed.
func (s *Shell) OnHide(f func()) {
	s.mu.Lock()
	s.onHide = append(s.onHide, f)
	s.mu.Unlock()
}

// Visible reports whether the window currently exists.
func (s *Shell) Visible() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wv != nil
}

// Show creates the window if it is not open, otherwise does nothing.
func (s *Shell) Show() {
	s.mu.Lock()
	if s.wv != nil { // already open: restore it if minimized and bring it forward
		hwnd := uintptr(s.wv.Window())
		s.mu.Unlock()
		procShowWindow.Call(hwnd, 9) // SW_RESTORE
		procSetForegroundWindow.Call(hwnd)
		return
	}
	s.mu.Unlock()

	created := make(chan struct{})
	go func() {
		// WebView2 and its window must live on one OS thread with a message loop.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		wv := webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath:  s.dataPath,
			AutoFocus: true,
			WindowOptions: webview2.WindowOptions{
				Title: s.title, Width: 1000, Height: 700, Center: true,
			},
		})
		if wv == nil {
			log.Print("shell: webview2 creation failed")
			close(created)
			return
		}
		for name, f := range s.binds {
			if err := wv.Bind(name, f); err != nil {
				log.Printf("shell: bind %s: %v", name, err)
			}
		}
		setWindowIcon(uintptr(wv.Window()))
		wv.Navigate(s.url)

		s.mu.Lock()
		s.wv = wv
		cbs := append([]func(){}, s.onShow...)
		s.mu.Unlock()
		close(created)
		for _, f := range cbs {
			go f()
		}

		wv.Run() // returns when the window is destroyed (close button or Hide)

		s.mu.Lock()
		s.wv = nil
		hcbs := append([]func(){}, s.onHide...)
		s.mu.Unlock()
		for _, f := range hcbs {
			go f()
		}
		debug.FreeOSMemory() // hand the window's heap back to Windows right away
	}()
	<-created
}

// Hide destroys the window and its WebView.
func (s *Shell) Hide() {
	s.mu.Lock()
	wv := s.wv
	s.mu.Unlock()
	if wv != nil {
		wv.Destroy()
	}
}

// Eval runs JS in the page; does nothing while hidden.
func (s *Shell) Eval(js string) {
	s.mu.Lock()
	wv := s.wv
	s.mu.Unlock()
	if wv == nil {
		return
	}
	wv.Dispatch(func() { wv.Eval(js) })
}

// Run shows the window and blocks on the tray loop until Quit.
func (s *Shell) Run() {
	runTray(s)
}
