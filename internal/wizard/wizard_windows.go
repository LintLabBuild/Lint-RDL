package wizard

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/lintlabbuild/lint-rdl/internal/brand"
)

// Choices are what the user picked.
type Choices struct {
	Dir       string // install folder
	Root      string // default download folder
	StartMenu bool
	Path      bool
	Autostart bool
}

// Config describes the wizard.
type Config struct {
	Title       string // window title, e.g. "rdl Setup"
	Version     string
	DefaultDir  string
	DefaultRoot string
	// Install does the work. The returned text is shown on the last page.
	Install func(Choices) (string, error)
	// Launch starts the program (the "Start rdl" box on the last page).
	Launch func()
}

// Run shows the wizard and returns when it is closed. It reports whether
// the installation finished successfully.
func Run(cfg Config) (bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w := &wiz{cfg: cfg}
	return w.run()
}

const (
	pageWelcome = iota
	pageDir
	pageRoot
	pageOptions
	pageInstall
	pageDone
	pageCount
)

const (
	idNext       = 1 // IDOK: Enter presses it
	idCancel     = 2 // IDCANCEL: Esc presses it
	idBack       = 3
	idBrowseDir  = 10
	idBrowseRoot = 11
	idStartMenu  = 20
	idPath       = 21
	idAutostart  = 22
	idLaunch     = 30

	wmCreate         = 0x0001
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmPaint          = 0x000F
	wmCommand        = 0x0111
	wmSetFont        = 0x0030
	wmCtlColorStatic = 0x0138
	wmCtlColorBtn    = 0x0135
	wmCtlColorEdit   = 0x0133
	wmApp            = 0x8000
	wmDone           = wmApp + 2

	wsChild, wsVisible, wsTabStop                       = 0x40000000, 0x10000000, 0x00010000
	wsCaption, wsSysMenu, wsMinimizeBox, wsClipChildren = 0x00C00000, 0x00080000, 0x00020000, 0x02000000
	wsBorder, wsExClientEdge                            = 0x00800000, 0x200
	bsPush, bsDefPush, bsAutoCheck                      = 0x0, 0x1, 0x3
	esAutoHScroll                                       = 0x80
	ssLeft, ssNoPrefix                                  = 0x0, 0x80
	pbsMarquee, pbmSetMarquee                           = 0x8, 0x040A
	bmGetCheck, bmSetCheck, bstChecked                  = 0x00F0, 0x00F1, 1

	swHide, swShow = 0, 5
	colorBtnFace   = 15
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")

	pRegisterClassEx    = user32.NewProc("RegisterClassExW")
	pCreateWindowEx     = user32.NewProc("CreateWindowExW")
	pDefWindowProc      = user32.NewProc("DefWindowProcW")
	pGetMessage         = user32.NewProc("GetMessageW")
	pIsDialogMessage    = user32.NewProc("IsDialogMessageW")
	pTranslateMsg       = user32.NewProc("TranslateMessage")
	pDispatchMsg        = user32.NewProc("DispatchMessageW")
	pPostMessage        = user32.NewProc("PostMessageW")
	pPostQuit           = user32.NewProc("PostQuitMessage")
	pDestroyWindow      = user32.NewProc("DestroyWindow")
	pShowWindow         = user32.NewProc("ShowWindow")
	pEnableWindow       = user32.NewProc("EnableWindow")
	pSendMessage        = user32.NewProc("SendMessageW")
	pSetWindowText      = user32.NewProc("SetWindowTextW")
	pGetWindowText      = user32.NewProc("GetWindowTextW")
	pGetWindowTextLen   = user32.NewProc("GetWindowTextLengthW")
	pLoadCursor         = user32.NewProc("LoadCursorW")
	pGetDC              = user32.NewProc("GetDC")
	pReleaseDC          = user32.NewProc("ReleaseDC")
	pBeginPaint         = user32.NewProc("BeginPaint")
	pEndPaint           = user32.NewProc("EndPaint")
	pFillRect           = user32.NewProc("FillRect")
	pDrawText           = user32.NewProc("DrawTextW")
	pGetClientRect      = user32.NewProc("GetClientRect")
	pAdjustWindowRectEx = user32.NewProc("AdjustWindowRectEx")
	pGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	pMessageBox         = user32.NewProc("MessageBoxW")
	pSetFocus           = user32.NewProc("SetFocus")
	pSetForeground      = user32.NewProc("SetForegroundWindow")
	pGetSysColorBrush   = user32.NewProc("GetSysColorBrush")
	pInvalidateRect     = user32.NewProc("InvalidateRect")
	pLoadIcon           = user32.NewProc("CreateIcon")
	pSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	pSendMessageIcon    = user32.NewProc("SendMessageW")

	pGetModuleHandle = kernel32.NewProc("GetModuleHandleW")

	pCreateFont        = gdi32.NewProc("CreateFontW")
	pCreateSolidBrush  = gdi32.NewProc("CreateSolidBrush")
	pDeleteObject      = gdi32.NewProc("DeleteObject")
	pSetBkMode         = gdi32.NewProc("SetBkMode")
	pSetTextColor      = gdi32.NewProc("SetTextColor")
	pSelectObject      = gdi32.NewProc("SelectObject")
	pGetDeviceCaps     = gdi32.NewProc("GetDeviceCaps")
	pStretchDIBits     = gdi32.NewProc("StretchDIBits")
	pSetStretchBltMode = gdi32.NewProc("SetStretchBltMode")

	pSHBrowse   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPath  = shell32.NewProc("SHGetPathFromIDListW")
	pCoInit     = ole32.NewProc("CoInitializeEx")
	pCoTaskFree = ole32.NewProc("CoTaskMemFree")
	pInitCC     = comctl32.NewProc("InitCommonControlsEx")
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
type rect struct{ left, top, right, bottom int32 }
type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}
type paintStruct struct {
	hdc       uintptr
	erase     int32
	rcPaint   rect
	restore   int32
	incUpdate int32
	rgb       [32]byte
}
type browseInfo struct {
	owner       uintptr
	root        uintptr
	displayName *uint16
	title       *uint16
	flags       uint32
	fn          uintptr
	lParam      uintptr
	image       int32
}
type bitmapInfoHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xppm, yppm    int32
	used, imp     uint32
}

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

type ctl struct {
	h    uintptr
	page int // -1 = always visible
}

type wiz struct {
	cfg  Config
	hwnd uintptr
	dpi  int32

	page      int
	ctls      []ctl
	font      uintptr
	fontBig   uintptr
	fontSmall uintptr
	white     uintptr
	panel     uintptr
	panelRGB  uint32
	logo      []byte // 128x128 BGRA, top-down, on the panel colour
	logoN     int

	next, back, cancel                   uintptr
	editDir, editRoot                    uintptr
	chkMenu, chkPath, chkAuto, chkLaunch uintptr
	progress, resultText                 uintptr

	mu      sync.Mutex
	result  string
	failure error
	done    bool
	ok      bool
}

var cur *wiz // the window procedure is one function: one wizard per process

func (w *wiz) sc(n int) uintptr { return uintptr(int32(n) * w.dpi / 96) }
func (w *wiz) sci(n int) int32  { return int32(n) * w.dpi / 96 }

const (
	winW, winH = 600, 420 // client size at 96 dpi
	panelW     = 180
	footerH    = 56
)

func (w *wiz) run() (bool, error) {
	pSetProcessDPIAware.Call()
	var icc = struct{ size, mask uint32 }{8, 0x3FF}
	pInitCC.Call(uintptr(unsafe.Pointer(&icc)))
	pCoInit.Call(0, 2) // apartment threaded, for the folder picker

	dc, _, _ := pGetDC.Call(0)
	dpi, _, _ := pGetDeviceCaps.Call(dc, 88) // LOGPIXELSX
	pReleaseDC.Call(0, dc)
	w.dpi = int32(dpi)
	if w.dpi < 96 {
		w.dpi = 96
	}
	w.prepareLogo()
	cur = w

	inst, _, _ := pGetModuleHandle.Call(0)
	cursor, _, _ := pLoadCursor.Call(0, 32512)
	w.white, _, _ = pCreateSolidBrush.Call(0xFFFFFF)
	w.panel, _, _ = pCreateSolidBrush.Call(uintptr(w.panelRGB))
	cls := wndClassEx{wndProc: syscall.NewCallback(wndProc), instance: inst, cursor: cursor,
		background: w.white, className: u16("rdl-setup-wizard")}
	cls.size = uint32(unsafe.Sizeof(cls))
	if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&cls))); r == 0 {
		return false, err
	}
	style := uintptr(wsCaption | wsSysMenu | wsMinimizeBox | wsClipChildren)
	rc := rect{0, 0, w.sci(winW), w.sci(winH)}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), style, 0, 0)
	ww, hh := rc.right-rc.left, rc.bottom-rc.top
	sw, _, _ := pGetSystemMetrics.Call(0)
	sh, _, _ := pGetSystemMetrics.Call(1)
	x, y := (int32(sw)-ww)/2, (int32(sh)-hh)/2
	hwnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(u16("rdl-setup-wizard"))), uintptr(unsafe.Pointer(u16(w.cfg.Title))),
		style, uintptr(x), uintptr(y), uintptr(ww), uintptr(hh), 0, 0, inst, 0)
	if hwnd == 0 {
		return false, err
	}
	w.hwnd = hwnd
	w.show(pageWelcome)
	pShowWindow.Call(hwnd, swShow)
	pSetForeground.Call(hwnd)

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if d, _, _ := pIsDialogMessage.Call(hwnd, uintptr(unsafe.Pointer(&m))); d != 0 {
			continue
		}
		pTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ok, nil
}

// prepareLogo composites the 128 px logo onto the side panel colour.
func (w *wiz) prepareLogo() {
	w.panelRGB = 0x2A1E16 // BGR of a dark blue-grey, used if the logo cannot be read
	img, err := png.Decode(bytes.NewReader(brand.PNG(128)))
	if err != nil {
		return
	}
	b := img.Bounds()
	// The logo is a dark tile; take the panel colour from its edge so they blend.
	r, g, bl, _ := img.At(b.Min.X+8, b.Min.Y+b.Dy()/2).RGBA()
	w.panelRGB = uint32(bl>>8)<<16 | uint32(g>>8)<<8 | uint32(r>>8)
	bg := image.NewNRGBA(b)
	pr, pg, pb := uint8(r>>8), uint8(g>>8), uint8(bl>>8)
	for i := 0; i < len(bg.Pix); i += 4 {
		bg.Pix[i], bg.Pix[i+1], bg.Pix[i+2], bg.Pix[i+3] = pr, pg, pb, 255
	}
	draw.Draw(bg, b, img, b.Min, draw.Over)
	w.logoN = b.Dx()
	w.logo = make([]byte, w.logoN*b.Dy()*4)
	for i := 0; i < len(bg.Pix); i += 4 {
		w.logo[i], w.logo[i+1], w.logo[i+2], w.logo[i+3] = bg.Pix[i+2], bg.Pix[i+1], bg.Pix[i], 255
	}
}

func (w *wiz) makeFont(h int, weight int) uintptr {
	f, _, _ := pCreateFont.Call(uintptr(int32(-h)*w.dpi/96), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16("Segoe UI"))))
	return f
}

func (w *wiz) add(page int, class, text string, style, exStyle uintptr, x, y, cx, cy int, id int, font uintptr) uintptr {
	inst, _, _ := pGetModuleHandle.Call(0)
	h, _, _ := pCreateWindowEx.Call(exStyle, uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(text))),
		style|wsChild, w.sc(x), w.sc(y), w.sc(cx), w.sc(cy), w.hwnd, uintptr(id), inst, 0)
	if font == 0 {
		font = w.font
	}
	pSendMessage.Call(h, wmSetFont, font, 1)
	w.ctls = append(w.ctls, ctl{h, page})
	return h
}

func (w *wiz) buildControls() {
	w.font = w.makeFont(15, 400)
	w.fontBig = w.makeFont(24, 600)
	w.fontSmall = w.makeFont(13, 400)
	left, width := panelW+28, winW-panelW-56
	tab := uintptr(wsTabStop)

	// Welcome
	w.add(pageWelcome, "STATIC", "Welcome to rdl Setup", wsVisible|ssNoPrefix, 0, left, 36, width, 40, 0, w.fontBig)
	w.add(pageWelcome, "STATIC", "This will install rdl, a download manager that keeps your downloads safe and organised, on your computer.\n\nIt takes less than a minute and does not need administrator rights.\n\nClick Next to continue.", wsVisible|ssNoPrefix, 0, left, 96, width, 160, 0, 0)

	// Install folder
	w.add(pageDir, "STATIC", "Where should rdl be installed?", wsVisible|ssNoPrefix, 0, left, 36, width, 40, 0, w.fontBig)
	w.add(pageDir, "STATIC", "rdl will be installed in the folder below. To use a different folder, click Browse and choose one.", wsVisible|ssNoPrefix, 0, left, 90, width, 50, 0, 0)
	w.editDir = w.add(pageDir, "EDIT", w.cfg.DefaultDir, wsVisible|tab|esAutoHScroll, wsExClientEdge, left, 150, width-96, 26, 0, 0)
	w.add(pageDir, "BUTTON", "Browse...", wsVisible|tab|bsPush, 0, left+width-86, 149, 86, 28, idBrowseDir, 0)
	w.add(pageDir, "STATIC", "About 15 MB of disk space is needed.", wsVisible|ssNoPrefix, 0, left, 190, width, 24, 0, w.fontSmall)

	// Download folder
	w.add(pageRoot, "STATIC", "Where should downloads go?", wsVisible|ssNoPrefix, 0, left, 36, width, 40, 0, w.fontBig)
	w.add(pageRoot, "STATIC", "Files you download with rdl are saved in this folder by default. You can add more folders later in the app.", wsVisible|ssNoPrefix, 0, left, 90, width, 50, 0, 0)
	w.editRoot = w.add(pageRoot, "EDIT", w.cfg.DefaultRoot, wsVisible|tab|esAutoHScroll, wsExClientEdge, left, 150, width-96, 26, 0, 0)
	w.add(pageRoot, "BUTTON", "Browse...", wsVisible|tab|bsPush, 0, left+width-86, 149, 86, 28, idBrowseRoot, 0)

	// Options
	w.add(pageOptions, "STATIC", "Choose your options", wsVisible|ssNoPrefix, 0, left, 36, width, 40, 0, w.fontBig)
	w.add(pageOptions, "STATIC", "Tick what you want rdl to set up.", wsVisible|ssNoPrefix, 0, left, 90, width, 24, 0, 0)
	w.chkMenu = w.add(pageOptions, "BUTTON", "Add rdl to the Start menu", wsVisible|tab|bsAutoCheck, 0, left, 126, width, 26, idStartMenu, 0)
	w.chkPath = w.add(pageOptions, "BUTTON", "Use rdl from any terminal (add to PATH)", wsVisible|tab|bsAutoCheck, 0, left, 160, width, 26, idPath, 0)
	w.chkAuto = w.add(pageOptions, "BUTTON", "Start rdl when I sign in to Windows", wsVisible|tab|bsAutoCheck, 0, left, 194, width, 26, idAutostart, 0)
	for _, c := range []uintptr{w.chkMenu, w.chkPath, w.chkAuto} {
		pSendMessage.Call(c, bmSetCheck, bstChecked, 0)
	}

	// Installing
	w.add(pageInstall, "STATIC", "Installing rdl", wsVisible|ssNoPrefix, 0, left, 36, width, 40, 0, w.fontBig)
	w.add(pageInstall, "STATIC", "Please wait while rdl is being set up...", wsVisible|ssNoPrefix, 0, left, 90, width, 24, 0, 0)
	w.progress = w.add(pageInstall, "msctls_progress32", "", wsVisible|pbsMarquee, 0, left, 130, width, 18, 0, 0)
	pSendMessage.Call(w.progress, pbmSetMarquee, 1, 30)

	// Done
	w.add(pageDone, "STATIC", "", wsVisible|ssNoPrefix, 0, left, 36, width, 40, 0, w.fontBig) // heading, set later
	w.resultText = w.add(pageDone, "STATIC", "", wsVisible|ssNoPrefix, 0, left, 90, width, 200, 0, 0)
	w.chkLaunch = w.add(pageDone, "BUTTON", "Start rdl now", wsVisible|tab|bsAutoCheck, 0, left, 300, width, 26, idLaunch, 0)
	pSendMessage.Call(w.chkLaunch, bmSetCheck, bstChecked, 0)

	// Footer buttons
	by := winH - footerH + 14
	w.back = w.add(-1, "BUTTON", "< Back", wsVisible|tab|bsPush, 0, winW-3*96-28, by, 88, 28, idBack, 0)
	w.next = w.add(-1, "BUTTON", "Next >", wsVisible|tab|bsDefPush, 0, winW-2*96-20, by, 88, 28, idNext, 0)
	w.cancel = w.add(-1, "BUTTON", "Cancel", wsVisible|tab|bsPush, 0, winW-96-12, by, 88, 28, idCancel, 0)
}

func (w *wiz) text(h uintptr) string {
	n, _, _ := pGetWindowTextLen.Call(h)
	buf := make([]uint16, n+1)
	pGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func (w *wiz) setText(h uintptr, s string) { pSetWindowText.Call(h, uintptr(unsafe.Pointer(u16(s)))) }
func (w *wiz) checked(h uintptr) bool {
	r, _, _ := pSendMessage.Call(h, bmGetCheck, 0, 0)
	return r == bstChecked
}

func (w *wiz) show(page int) {
	w.page = page
	for _, c := range w.ctls {
		if c.page == -1 || c.page == page {
			pShowWindow.Call(c.h, swShow)
		} else {
			pShowWindow.Call(c.h, swHide)
		}
	}
	en := func(h uintptr, on bool) {
		v := uintptr(0)
		if on {
			v = 1
		}
		pEnableWindow.Call(h, v)
	}
	switch page {
	case pageWelcome:
		w.setText(w.next, "Next >")
		en(w.back, false)
		en(w.next, true)
		en(w.cancel, true)
	case pageDir, pageRoot:
		w.setText(w.next, "Next >")
		en(w.back, true)
		en(w.next, true)
		en(w.cancel, true)
	case pageOptions:
		w.setText(w.next, "Install")
		en(w.back, true)
		en(w.next, true)
		en(w.cancel, true)
	case pageInstall:
		en(w.back, false)
		en(w.next, false)
		en(w.cancel, false)
	case pageDone:
		w.setText(w.next, "Finish")
		pShowWindow.Call(w.back, swHide)
		pShowWindow.Call(w.cancel, swHide)
		en(w.next, true)
	}
	pInvalidateRect.Call(w.hwnd, 0, 1)
	pSetFocus.Call(w.next)
}

func (w *wiz) browse(edit uintptr, title string) {
	display := make([]uint16, 260)
	bi := browseInfo{owner: w.hwnd, displayName: &display[0], title: u16(title), flags: 0x1 | 0x40 | 0x10} // folders only, new style, edit box
	pidl, _, _ := pSHBrowse.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return
	}
	defer pCoTaskFree.Call(pidl)
	path := make([]uint16, 260)
	if r, _, _ := pSHGetPath.Call(pidl, uintptr(unsafe.Pointer(&path[0]))); r != 0 {
		w.setText(edit, syscall.UTF16ToString(path))
	}
}

func (w *wiz) box(text string) {
	pMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(w.cfg.Title))), 0x30) // warning icon
}

func (w *wiz) onNext() {
	switch w.page {
	case pageWelcome:
		w.show(pageDir)
	case pageDir:
		if d := w.text(w.editDir); !filepath.IsAbs(d) {
			w.box("Please enter a full folder path, such as C:\\Users\\you\\rdl.")
			return
		}
		w.show(pageRoot)
	case pageRoot:
		if d := w.text(w.editRoot); !filepath.IsAbs(d) {
			w.box("Please enter a full folder path, such as C:\\Users\\you\\Downloads.")
			return
		}
		w.show(pageOptions)
	case pageOptions:
		w.startInstall()
	case pageDone:
		w.mu.Lock()
		ok := w.ok
		w.mu.Unlock()
		if ok && w.checked(w.chkLaunch) && w.cfg.Launch != nil {
			w.cfg.Launch()
		}
		pDestroyWindow.Call(w.hwnd)
	}
}

func (w *wiz) startInstall() {
	c := Choices{
		Dir:       filepath.Clean(w.text(w.editDir)),
		Root:      filepath.Clean(w.text(w.editRoot)),
		StartMenu: w.checked(w.chkMenu),
		Path:      w.checked(w.chkPath),
		Autostart: w.checked(w.chkAuto),
	}
	w.show(pageInstall)
	go func() {
		var out string
		var err error
		if w.cfg.Install == nil {
			err = errors.New("nothing to install")
		} else {
			out, err = w.cfg.Install(c)
		}
		w.mu.Lock()
		w.result, w.failure, w.done, w.ok = out, err, true, err == nil
		w.mu.Unlock()
		pPostMessage.Call(w.hwnd, wmDone, 0, 0)
	}()
}

func (w *wiz) onDone() {
	w.mu.Lock()
	out, err := w.result, w.failure
	w.mu.Unlock()
	w.show(pageDone)
	// The heading is the first control of this page.
	var heading uintptr
	for _, c := range w.ctls {
		if c.page == pageDone {
			heading = c.h
			break
		}
	}
	if err != nil {
		w.setText(heading, "Setup failed")
		w.setText(w.resultText, err.Error()+"\n\n"+out)
		pShowWindow.Call(w.chkLaunch, swHide)
		w.setText(w.next, "Close")
		return
	}
	w.setText(heading, "rdl is installed")
	w.setText(w.resultText, "rdl is ready. Its icon sits next to the clock; click it to open your downloads, or use the Start menu.\n\n"+tidy(out))
}

// tidy keeps the installer's lines short enough for the page.
func tidy(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 6 {
		lines = lines[:6]
	}
	return strings.Join(lines, "\n")
}

func (w *wiz) onCancel() {
	w.mu.Lock()
	busy := w.page == pageInstall
	w.mu.Unlock()
	if busy {
		return
	}
	if w.page == pageDone {
		pDestroyWindow.Call(w.hwnd)
		return
	}
	const mbYesNo, iconQuestion, idYes = 0x4, 0x20, 6
	r, _, _ := pMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(u16("Exit rdl Setup? rdl will not be installed."))),
		uintptr(unsafe.Pointer(u16(w.cfg.Title))), mbYesNo|iconQuestion)
	if r == idYes {
		pDestroyWindow.Call(w.hwnd)
	}
}

func (w *wiz) paint() {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	// side panel
	pr := rect{0, 0, w.sci(panelW), w.sci(winH)}
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&pr)), w.panel)
	// footer
	fr := rect{w.sci(panelW), w.sci(winH - footerH), w.sci(winW), w.sci(winH)}
	face, _, _ := pGetSysColorBrush.Call(colorBtnFace)
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&fr)), face)
	// logo
	if len(w.logo) > 0 {
		size := w.sci(104)
		bi := bitmapInfoHeader{size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(w.logoN), height: -int32(w.logoN), planes: 1, bits: 32}
		pSetStretchBltMode.Call(hdc, 4) // HALFTONE
		pStretchDIBits.Call(hdc, uintptr(int32(w.sci(panelW)-size)/2), uintptr(w.sci(48)), uintptr(size), uintptr(size),
			0, 0, uintptr(w.logoN), uintptr(w.logoN), uintptr(unsafe.Pointer(&w.logo[0])), uintptr(unsafe.Pointer(&bi)), 0, 0xCC0020)
	}
	pSetBkMode.Call(hdc, 1)
	pSetTextColor.Call(hdc, 0xFFFFFF)
	old, _, _ := pSelectObject.Call(hdc, w.fontBig)
	tr := rect{w.sci(8), w.sci(168), w.sci(panelW - 8), w.sci(206)}
	pDrawText.Call(hdc, uintptr(unsafe.Pointer(u16("rdl"))), ^uintptr(0), uintptr(unsafe.Pointer(&tr)), 0x1) // DT_CENTER
	pSelectObject.Call(hdc, w.fontSmall)
	pSetTextColor.Call(hdc, 0xC8C0B8)
	tr = rect{w.sci(8), w.sci(206), w.sci(panelW - 8), w.sci(250)}
	label := "Download manager"
	if w.cfg.Version != "" && w.cfg.Version != "dev" {
		label += "\nversion " + w.cfg.Version
	}
	pDrawText.Call(hdc, uintptr(unsafe.Pointer(u16(label))), ^uintptr(0), uintptr(unsafe.Pointer(&tr)), 0x1)
	pSelectObject.Call(hdc, old)
}

func wndProc(hwnd, m, wp, lp uintptr) uintptr {
	w := cur
	if w == nil {
		r, _, _ := pDefWindowProc.Call(hwnd, m, wp, lp)
		return r
	}
	switch m {
	case wmCreate:
		w.hwnd = hwnd
		w.buildControls()
		return 0
	case wmPaint:
		w.paint()
		return 0
	case wmCtlColorStatic, wmCtlColorBtn:
		// text and check boxes sit on the white page
		pSetBkMode.Call(wp, 1)
		return w.white
	case wmCommand:
		switch int(wp & 0xFFFF) {
		case idNext:
			w.onNext()
		case idBack:
			if w.page > pageWelcome && w.page < pageInstall {
				w.show(w.page - 1)
			}
		case idCancel:
			w.onCancel()
		case idBrowseDir:
			w.browse(w.editDir, "Choose the folder to install rdl in")
		case idBrowseRoot:
			w.browse(w.editRoot, "Choose the folder for your downloads")
		}
		return 0
	case wmDone:
		w.onDone()
		return 0
	case wmClose:
		w.onCancel()
		return 0
	case wmDestroy:
		pPostQuit.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, m, wp, lp)
	return r
}
