package tray

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Item is one line of the tray menu.
type Item struct {
	ID       uint32 // returned to OnSelect; must be > 0
	Label    string
	Checked  bool
	Disabled bool
	Sep      bool // a separator line (the other fields are ignored)
}

// Config describes the tray icon.
type Config struct {
	Tooltip  func() string // up to 127 characters; called every Interval and at start
	Menu     func() []Item // called each time the menu opens
	OnSelect func(id uint32)
	OnOpen   func()        // left click on the icon
	Interval time.Duration // how often Tooltip is refreshed; 0 = 5 s
}

const (
	className = "rdl-tray-window"

	wmDestroy  = 0x0002
	wmClose    = 0x0010
	wmTimer    = 0x0113
	wmNull     = 0x0000
	wmLButtonU = 0x0202
	wmRButtonU = 0x0205
	wmContext  = 0x007B
	wmCallback = 0x8000 + 1 // WM_APP + 1

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x1
	nifIcon    = 0x2
	nifTip     = 0x4

	mfString    = 0x0
	mfGrayed    = 0x1
	mfChecked   = 0x8
	mfSeparator = 0x800

	tpmRightButton = 0x2
	tpmReturnCmd   = 0x100
	tpmBottomAlign = 0x20
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassEx   = user32.NewProc("RegisterClassExW")
	pCreateWindowEx    = user32.NewProc("CreateWindowExW")
	pDefWindowProc     = user32.NewProc("DefWindowProcW")
	pGetMessage        = user32.NewProc("GetMessageW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pDispatchMessage   = user32.NewProc("DispatchMessageW")
	pPostMessage       = user32.NewProc("PostMessageW")
	pPostQuitMessage   = user32.NewProc("PostQuitMessage")
	pDestroyWindow     = user32.NewProc("DestroyWindow")
	pFindWindow        = user32.NewProc("FindWindowW")
	pSetTimer          = user32.NewProc("SetTimer")
	pKillTimer         = user32.NewProc("KillTimer")
	pRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	pCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	pAppendMenu        = user32.NewProc("AppendMenuW")
	pTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	pDestroyMenu       = user32.NewProc("DestroyMenu")
	pSetForeground     = user32.NewProc("SetForegroundWindow")
	pGetCursorPos      = user32.NewProc("GetCursorPos")
	pCreateIcon        = user32.NewProc("CreateIcon")
	pDestroyIcon       = user32.NewProc("DestroyIcon")
	pLoadCursor        = user32.NewProc("LoadCursorW")
	pMessageBox        = user32.NewProc("MessageBoxW")
	pShellNotifyIcon   = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandle   = kernel32.NewProc("GetModuleHandleW")
	pCreateMutex       = kernel32.NewProc("CreateMutexW")
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type point struct{ x, y int32 }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type notifyIconData struct {
	size            uint32
	hwnd            uintptr
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            uintptr
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	timeout         uint32
	infoTitle       [64]uint16
	infoFlags       uint32
	guid            [16]byte
	balloonIcon     uintptr
}

// The window procedure is a package-level callback, so one tray per process.
var (
	cur         *state
	curMu       sync.Mutex
	taskbarMsg  uintptr
	wndProcOnce sync.Once
	wndProcPtr  uintptr
)

type state struct {
	cfg      Config
	hwnd     uintptr
	icon     uintptr
	lastOpen time.Time
}

func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// AlreadyRunning takes a per-user lock for the tray app. It returns true
// when another tray app holds it (so this one should exit).
func AlreadyRunning() bool {
	h, _, err := pCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(utf16(`Local\rdl-tray-app`))))
	if h == 0 {
		return false
	}
	return err == syscall.Errno(183) // ERROR_ALREADY_EXISTS; the handle stays open until exit
}

// CloseRunning asks a running tray app to remove its icon and exit.
func CloseRunning() bool {
	h, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(utf16(className))), 0)
	if h == 0 {
		return false
	}
	pPostMessage.Call(h, wmClose, 0, 0)
	return true
}

// MessageBox shows a dialog. With yesNo it returns true for Yes; otherwise
// it has one OK button and returns true.
func MessageBox(title, text string, yesNo bool) bool {
	const mbYesNo, mbOK, iconInfo, iconQuestion, idYes = 0x4, 0x0, 0x40, 0x20, 6
	flags := uintptr(mbOK | iconInfo)
	if yesNo {
		flags = mbYesNo | iconQuestion
	}
	r, _, _ := pMessageBox.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(title))), flags)
	if yesNo {
		return r == idYes
	}
	return true
}

// Run shows the icon and runs the message loop on the calling goroutine
// until Quit is called or the window closes.
func Run(cfg Config) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if cfg.Interval <= 0 {
		cfg.Interval = 5 * time.Second
	}
	wndProcOnce.Do(func() { wndProcPtr = syscall.NewCallback(wndProc) })
	taskbarMsg, _, _ = pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))

	inst, _, _ := pGetModuleHandle.Call(0)
	cursor, _, _ := pLoadCursor.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{wndProc: wndProcPtr, instance: inst, cursor: cursor, className: utf16(className)}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	s := &state{cfg: cfg}
	s.icon = makeIcon()
	curMu.Lock()
	cur = s
	curMu.Unlock()
	// A plain hidden top-level window (not message-only) so it gets the
	// "TaskbarCreated" broadcast and the icon can come back after Explorer restarts.
	hwnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(utf16(className))), uintptr(unsafe.Pointer(utf16("rdl"))),
		0, 0, 0, 0, 0, 0, 0, inst, 0)
	if hwnd == 0 {
		return err
	}
	s.hwnd = hwnd
	s.notify(nimAdd)
	pSetTimer.Call(hwnd, 1, uintptr(cfg.Interval/time.Millisecond), 0)

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 { // 0 = WM_QUIT, -1 = error
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	if s.icon != 0 {
		pDestroyIcon.Call(s.icon)
	}
	return nil
}

// Quit removes the icon and ends Run. Safe to call from any goroutine.
func Quit() {
	curMu.Lock()
	s := cur
	curMu.Unlock()
	if s != nil && s.hwnd != 0 {
		pPostMessage.Call(s.hwnd, wmClose, 0, 0)
	}
}

func (s *state) notify(op uintptr) {
	var nid notifyIconData
	nid.size = uint32(unsafe.Sizeof(nid))
	nid.hwnd = s.hwnd
	nid.id = 1
	nid.flags = nifMessage | nifIcon | nifTip
	nid.callbackMessage = wmCallback
	nid.icon = s.icon
	tip := "rdl"
	if s.cfg.Tooltip != nil {
		tip = s.cfg.Tooltip()
	}
	t, _ := syscall.UTF16FromString(tip)
	if len(t) > len(nid.tip) {
		t = append(t[:len(nid.tip)-1], 0)
	}
	copy(nid.tip[:], t)
	pShellNotifyIcon.Call(op, uintptr(unsafe.Pointer(&nid)))
}

func (s *state) showMenu() {
	if s.cfg.Menu == nil {
		return
	}
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	for _, it := range s.cfg.Menu() {
		if it.Sep {
			pAppendMenu.Call(menu, mfSeparator, 0, 0)
			continue
		}
		flags := uintptr(mfString)
		if it.Checked {
			flags |= mfChecked
		}
		if it.Disabled {
			flags |= mfGrayed
		}
		pAppendMenu.Call(menu, flags, uintptr(it.ID), uintptr(unsafe.Pointer(utf16(it.Label))))
	}
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Without this the menu does not close when the user clicks elsewhere.
	pSetForeground.Call(s.hwnd)
	id, _, _ := pTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd|tpmBottomAlign,
		uintptr(pt.x), uintptr(pt.y), 0, s.hwnd, 0)
	pPostMessage.Call(s.hwnd, wmNull, 0, 0)
	if id != 0 && s.cfg.OnSelect != nil {
		go s.cfg.OnSelect(uint32(id)) // never block the message loop
	}
}

func wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	curMu.Lock()
	s := cur
	curMu.Unlock()
	if s != nil {
		switch {
		case message == wmCallback:
			switch uint32(lParam) {
			case wmLButtonU:
				// A double click sends two; open once.
				if time.Since(s.lastOpen) > time.Second && s.cfg.OnOpen != nil {
					s.lastOpen = time.Now()
					go s.cfg.OnOpen()
				}
			case wmRButtonU, wmContext:
				s.showMenu()
			}
			return 0
		case message == wmTimer:
			s.notify(nimModify)
			return 0
		case taskbarMsg != 0 && message == uintptr(taskbarMsg):
			s.notify(nimAdd) // Explorer restarted
			return 0
		case message == wmClose:
			pDestroyWindow.Call(hwnd)
			return 0
		case message == wmDestroy:
			pKillTimer.Call(hwnd, 1)
			s.notify(nimDelete)
			pPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := pDefWindowProc.Call(hwnd, message, wParam, lParam)
	return r
}

// makeIcon draws a 32x32 icon: a blue disc with a white down arrow
// (download) over a bar, with smooth edges. Rows run top to bottom.
func makeIcon() uintptr {
	const n = 32
	xor := make([]byte, n*n*4)
	and := make([]byte, n*4)              // 1-bit mask, rows padded to 4 bytes; all 0 = use the colour bitmap
	cover := func(x, y float64) float64 { // 0..1 coverage of the shape at a point
		dx, dy := x-15.5, y-15.5
		if dx*dx+dy*dy > 15.2*15.2 {
			return 0
		}
		return 1
	}
	white := func(x, y float64) bool {
		inShaft := x >= 13.5 && x <= 18.5 && y >= 6 && y <= 15
		// head: triangle from (8,14) (24,14) to (16,23)
		inHead := y >= 14 && y <= 23 && x >= 8+(y-14)*(8.0/9.0) && x <= 24-(y-14)*(8.0/9.0)
		inBar := x >= 8 && x <= 24 && y >= 24.5 && y <= 26.5
		return inShaft || inHead || inBar
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			// 4x4 supersampling for smooth edges
			var a, w float64
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					px, py := float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4
					if cover(px, py) > 0 {
						a++
						if white(px, py) {
							w++
						}
					}
				}
			}
			i := (y*n + x) * 4
			alpha := a / 16
			if alpha == 0 {
				continue
			}
			f := w / a // share of white among covered samples
			// blue (#2563eb) mixed with white
			r, g, b := 0x25+(255-0x25)*f, 0x63+(255-0x63)*f, 0xeb+(255-0xeb)*f
			// straight (not premultiplied) BGRA, as icons store it
			xor[i+0] = byte(b)
			xor[i+1] = byte(g)
			xor[i+2] = byte(r)
			xor[i+3] = byte(alpha * 255)
		}
	}
	h, _, _ := pCreateIcon.Call(0, n, n, 1, 32, uintptr(unsafe.Pointer(&and[0])), uintptr(unsafe.Pointer(&xor[0])))
	return h
}
