package shell

import (
	"log"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32                      = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIcon          = shell32.NewProc("Shell_NotifyIconW")
	procFindWindowEx             = user32.NewProc("FindWindowExW")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
)

// notifyIconData mirrors NOTIFYICONDATAW (same layout as fyne.io/systray's).
type notifyIconData struct {
	Size                       uint32
	Wnd                        windows.Handle
	ID, Flags, CallbackMessage uint32
	Icon                       windows.Handle
	Tip                        [128]uint16
	State, StateMask           uint32
	Info                       [256]uint16
	Timeout, Version           uint32
	InfoTitle                  [64]uint16
	InfoFlags                  uint32
	GuidItem                   windows.GUID
	BalloonIcon                windows.Handle
}

// trayWindow finds the hidden window fyne.io/systray created for our icon:
// class "SystrayClass", owned by this process (other apps may use the same
// library).
func trayWindow() windows.Handle {
	cls, _ := windows.UTF16PtrFromString("SystrayClass")
	me := uint32(os.Getpid())
	var h uintptr
	for {
		h, _, _ = procFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(cls)), 0)
		if h == 0 {
			return 0
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
		if pid == me {
			return windows.Handle(h)
		}
	}
}

func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// notifier shows tray notifications (Windows 11 shows them as toasts),
// at most one every few seconds; messages in between are summed up.
type notifier struct {
	mu      sync.Mutex
	last    time.Time
	pending int
	timer   *time.Timer
}

const notifyGap = 4 * time.Second

func (n *notifier) show(title, body string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if wait := notifyGap - time.Since(n.last); wait > 0 {
		n.pending++
		if n.timer == nil {
			n.timer = time.AfterFunc(wait, n.flush)
		}
		return
	}
	n.last = time.Now()
	balloon(title, body)
}

func (n *notifier) flush() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.timer = nil
	if n.pending == 0 {
		return
	}
	count := n.pending
	n.pending = 0
	n.last = time.Now()
	if count == 1 {
		balloon("SlimChat", "1 new message")
	} else {
		balloon("SlimChat", itoa(count)+" new messages")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func balloon(title, body string) {
	h := trayWindow()
	if h == 0 {
		return
	}
	const (
		NIM_MODIFY = 0x1
		NIF_INFO   = 0x10
		NIIF_USER  = 0x4
		NIIF_LARGE = 0x20
	)
	nid := notifyIconData{Wnd: h, ID: 100, Flags: NIF_INFO, InfoFlags: NIIF_USER | NIIF_LARGE}
	nid.Size = uint32(unsafe.Sizeof(nid))
	copyUTF16(nid.InfoTitle[:], title)
	copyUTF16(nid.Info[:], body)
	if r, _, err := procShellNotifyIcon.Call(NIM_MODIFY, uintptr(unsafe.Pointer(&nid))); r == 0 {
		log.Printf("shell: notification: %v", err)
	}
}

var notes notifier

// Notify shows a notification unless the SlimChat window is in front.
func (s *Shell) Notify(title, body string) {
	s.mu.Lock()
	wv := s.wv
	s.mu.Unlock()
	if wv != nil {
		fg, _, _ := procGetForegroundWindow.Call()
		if fg == uintptr(wv.Window()) {
			return
		}
	}
	notes.show(title, body)
}

var (
	procLookupIconIdFromDirectoryEx = user32.NewProc("LookupIconIdFromDirectoryEx")
	procCreateIconFromResourceEx    = user32.NewProc("CreateIconFromResourceEx")
	procSendMessage                 = user32.NewProc("SendMessageW")
)

// iconFromICO picks the best image of an ICO file for size px and makes an HICON.
func iconFromICO(ico []byte, px int) uintptr {
	if len(ico) < 6 {
		return 0
	}
	off, _, _ := procLookupIconIdFromDirectoryEx.Call(uintptr(unsafe.Pointer(&ico[0])), 1, uintptr(px), uintptr(px), 0)
	if off == 0 || int(off) >= len(ico) {
		return 0
	}
	// the directory entry for that image says how long it is
	n := len(ico) - int(off)
	for i := 0; i < int(ico[4]); i++ {
		e := ico[6+16*i:]
		if int(uint32(e[12])|uint32(e[13])<<8|uint32(e[14])<<16|uint32(e[15])<<24) == int(off) {
			n = int(uint32(e[8]) | uint32(e[9])<<8 | uint32(e[10])<<16 | uint32(e[11])<<24)
		}
	}
	h, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&ico[off])), uintptr(n), 1, 0x00030000, uintptr(px), uintptr(px), 0)
	return h
}

// setWindowIcon gives a window the logo in its title bar and taskbar button.
func setWindowIcon(hwnd uintptr) {
	const WM_SETICON = 0x0080
	if big := iconFromICO(trayICO, 48); big != 0 {
		procSendMessage.Call(hwnd, WM_SETICON, 1, big)
	}
	if small := iconFromICO(trayICO, 16); small != 0 {
		procSendMessage.Call(hwnd, WM_SETICON, 0, small)
	}
}
