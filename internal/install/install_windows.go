package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/lintlabbuild/lint-rdl/internal/tray"
)

// Options are the choices of Install.
type Options struct {
	NoLaunch    bool // do not start the tray app afterwards
	Version     string
	Dir         string // install folder; "" = the current one (default %LOCALAPPDATA%\Programs\rdl)
	SrcDir      string // where rdl.exe and rdl-tray.exe are; "" = next to the running program
	NoPath      bool   // do not add the folder to PATH
	NoStartMenu bool   // no Start menu shortcut
	NoAutostart bool   // do not start the tray app at login
}

const (
	createNoWindow  = 0x08000000
	detachedProcess = 0x00000008
	runKey          = `Software\Microsoft\Windows\CurrentVersion\Run`
	uninstallKey    = `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + AppName
	envKey          = `Environment`
)

var (
	advapi32        = syscall.NewLazyDLL("advapi32.dll")
	pRegCreateKeyEx = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueEx  = advapi32.NewProc("RegSetValueExW")
	pRegDeleteValue = advapi32.NewProc("RegDeleteValueW")
	pRegDeleteKey   = advapi32.NewProc("RegDeleteKeyW")
	user32          = syscall.NewLazyDLL("user32.dll")
	pSendMsgTimeout = user32.NewProc("SendMessageTimeoutW")
)

var dirOverride string

// DefaultDir is the install folder when the user does not choose one.
func DefaultDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		h, _ := os.UserHomeDir()
		base = filepath.Join(h, "AppData", "Local")
	}
	return filepath.Join(base, "Programs", AppName)
}

// Dir is where rdl is installed: the folder chosen at install time (kept in
// the "Apps" entry), else %LOCALAPPDATA%\Programs\rdl.
func Dir() string {
	if dirOverride != "" {
		return dirOverride
	}
	if d, ok := regGetString(uninstallKey, "InstallLocation"); ok && d != "" {
		return d
	}
	return DefaultDir()
}

func exePath(name string) string { return filepath.Join(Dir(), name) }

// Installed reports whether the running program lives in the install folder.
func Installed() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Dir(exe), Dir())
}

func utf16p(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

// ---- registry (current user) ----

func regOpen(sub string, access uint32) (syscall.Handle, error) {
	var h syscall.Handle
	err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16p(sub), 0, access, &h)
	return h, err
}

func regCreate(sub string) (syscall.Handle, error) {
	var h syscall.Handle
	r, _, _ := pRegCreateKeyEx.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16p(sub))),
		0, 0, 0, uintptr(syscall.KEY_SET_VALUE|syscall.KEY_QUERY_VALUE), 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return 0, syscall.Errno(r)
	}
	return h, nil
}

func regGetString(sub, name string) (string, bool) {
	h, err := regOpen(sub, syscall.KEY_QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer syscall.RegCloseKey(h)
	var typ, n uint32
	if syscall.RegQueryValueEx(h, utf16p(name), nil, &typ, nil, &n) != nil || n == 0 {
		return "", false
	}
	buf := make([]uint16, n/2+1)
	n = uint32(len(buf)) * 2
	if syscall.RegQueryValueEx(h, utf16p(name), nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func regSet(sub, name string, typ uint32, data []byte) error {
	h, err := regCreate(sub)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(h)
	var p uintptr
	if len(data) > 0 {
		p = uintptr(unsafe.Pointer(&data[0]))
	}
	r, _, _ := pRegSetValueEx.Call(uintptr(h), uintptr(unsafe.Pointer(utf16p(name))), 0, uintptr(typ), p, uintptr(len(data)))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func regSetString(sub, name, val string, typ uint32) error {
	u, _ := syscall.UTF16FromString(val) // includes the closing NUL
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return regSet(sub, name, typ, b)
}

func regSetDword(sub, name string, v uint32) error {
	return regSet(sub, name, syscall.REG_DWORD, []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
}

func regDeleteValue(sub, name string) {
	h, err := regOpen(sub, syscall.KEY_SET_VALUE)
	if err != nil {
		return
	}
	defer syscall.RegCloseKey(h)
	pRegDeleteValue.Call(uintptr(h), uintptr(unsafe.Pointer(utf16p(name))))
}

func regDeleteKey(sub string) {
	pRegDeleteKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16p(sub))))
}

// broadcastEnvChange tells Explorer and new terminals to re-read PATH.
func broadcastEnvChange() {
	const hwndBroadcast, wmSettingChange, smtoAbortIfHung = 0xffff, 0x001A, 0x2
	var res uintptr
	pSendMsgTimeout.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(utf16p("Environment"))),
		smtoAbortIfHung, 3000, uintptr(unsafe.Pointer(&res)))
}

func editPath(add bool, dir string) (bool, error) {
	cur, _ := regGetString(envKey, "Path")
	var next string
	var changed bool
	if add {
		next, changed = PathAdd(cur, dir)
	} else {
		next, changed = PathRemove(cur, dir)
	}
	if !changed {
		return false, nil
	}
	// REG_EXPAND_SZ keeps entries such as %USERPROFILE%\bin working.
	if err := regSetString(envKey, "Path", next, syscall.REG_EXPAND_SZ); err != nil {
		return false, err
	}
	broadcastEnvChange()
	return true, nil
}

// ---- autostart (tray app at login) ----

func trayCommand() string { return `"` + exePath("rdl-tray.exe") + `"` }

// SetAutostart starts (or stops starting) the tray app when you log in.
func SetAutostart(on bool) error {
	if !on {
		regDeleteValue(runKey, AppName)
		return nil
	}
	return regSetString(runKey, AppName, trayCommand(), syscall.REG_SZ)
}

// Autostart reports whether the tray app starts at login.
func Autostart() bool {
	_, ok := regGetString(runKey, AppName)
	return ok
}

// ---- files ----

func startMenuLink() string {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "rdl.lnk")
}

// startMenuTarget is what the Start menu entry opens: the desktop window
// when it is installed, else the tray app.
func startMenuTarget() string {
	if p := AppPath(); p != "" {
		return p
	}
	return exePath("rdl-tray.exe")
}

func hidden(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return c
}

// copyExe puts src at dst. A running program can be renamed but not
// overwritten, so an old copy is moved aside first.
func copyExe(src, dst string) error {
	if strings.EqualFold(src, dst) {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		os.Remove(dst + ".old")
		if err := os.Rename(dst, dst+".old"); err != nil {
			return err
		}
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func makeShortcut(link, target, dir string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	// Values travel in environment variables, never in the script text.
	const ps = `$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:RDL_LNK);` +
		`$s.TargetPath=$env:RDL_TARGET;$s.WorkingDirectory=$env:RDL_DIR;$s.Description='rdl download manager';$s.Save()`
	c := hidden("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ps)
	c.Env = append(os.Environ(), "RDL_LNK="+link, "RDL_TARGET="+target, "RDL_DIR="+dir)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Install copies rdl.exe and rdl-tray.exe (found next to the running
// program) into Dir, adds it to PATH, adds the Start menu entry and the
// "Apps" entry, makes the tray app start at login and, unless NoLaunch,
// starts it. It is safe to run again (an update).
func Install(o Options, w io.Writer) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(self); err == nil {
		self = r
	}
	srcDir := filepath.Dir(self)
	if o.SrcDir != "" {
		srcDir = o.SrcDir
	}
	old := Dir()
	if o.Dir != "" {
		abs, err := filepath.Abs(o.Dir)
		if err != nil {
			return err
		}
		dirOverride = abs
	}
	dir := Dir()
	moved := !samePath(old, dir) && fileExists(filepath.Join(old, "rdl.exe"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Close the old tray app so its files can be replaced and it can come back fresh.
	if tray.CloseRunning() {
		fmt.Fprintln(w, "Closed the running tray app (it will start again).")
	}
	for _, name := range []string{"rdl.exe", "rdl-tray.exe"} {
		src := filepath.Join(srcDir, name)
		if _, err := os.Stat(src); err != nil {
			if name == "rdl.exe" {
				src = self
			} else {
				return errors.New("rdl-tray.exe was not found next to rdl.exe; keep both files from the download together")
			}
		}
		if err := copyExe(src, exePath(name)); err != nil {
			return fmt.Errorf("copying %s to %s: %v (is rdl still running? quit it from the tray icon and try again)", name, dir, err)
		}
	}
	fmt.Fprintf(w, "Installed rdl.exe and rdl-tray.exe in %s\n", dir)
	// The desktop window is optional: copy it when it came with the download.
	if src := filepath.Join(srcDir, "rdl-app.exe"); fileExists(src) {
		if err := copyExe(src, exePath("rdl-app.exe")); err != nil {
			fmt.Fprintf(w, "Could not copy rdl-app.exe: %v\n", err)
		}
	}
	if moved {
		// An earlier copy in another folder: take it out of PATH and delete its files.
		editPath(false, old)
		os.Remove(filepath.Join(old, "rdl.exe"))
		os.Remove(filepath.Join(old, "rdl-tray.exe"))
		os.Remove(filepath.Join(old, "rdl-app.exe"))
		os.Remove(filepath.Join(old, "rdl.exe.old"))
		os.Remove(filepath.Join(old, "rdl-tray.exe.old"))
		os.Remove(old) // only if empty
	}

	if o.NoPath {
		editPath(false, dir)
	} else if changed, err := editPath(true, dir); err != nil {
		fmt.Fprintf(w, "Could not add %s to PATH: %v\n", dir, err)
	} else if changed {
		fmt.Fprintln(w, "Added it to your PATH: open a new terminal and `rdl` works from any folder.")
	} else {
		fmt.Fprintln(w, "It is already on your PATH.")
	}

	if o.NoStartMenu {
		os.Remove(startMenuLink())
	} else if err := makeShortcut(startMenuLink(), startMenuTarget(), dir); err != nil {
		fmt.Fprintf(w, "Could not create the Start menu shortcut: %v\n", err)
	} else {
		fmt.Fprintln(w, "Added \"rdl\" to the Start menu.")
	}

	if err := SetAutostart(!o.NoAutostart); err != nil {
		fmt.Fprintf(w, "Could not set start at login: %v\n", err)
	} else if !o.NoAutostart {
		fmt.Fprintln(w, "rdl starts at login (tray icon + background service).")
	}
	// An older `rdl serve --install` task would start a second, visible console service.
	hidden("schtasks", "/Delete", "/TN", "rdl", "/F").Run()

	ver := o.Version
	if ver == "" {
		ver = "0"
	}
	regSetString(uninstallKey, "DisplayName", "rdl download manager", syscall.REG_SZ)
	regSetString(uninstallKey, "DisplayVersion", ver, syscall.REG_SZ)
	regSetString(uninstallKey, "Publisher", "LintLabBuild", syscall.REG_SZ)
	regSetString(uninstallKey, "InstallLocation", dir, syscall.REG_SZ)
	regSetString(uninstallKey, "DisplayIcon", exePath("rdl-tray.exe"), syscall.REG_SZ)
	regSetString(uninstallKey, "UninstallString", `"`+exePath("rdl.exe")+`" uninstall`, syscall.REG_SZ)
	regSetDword(uninstallKey, "NoModify", 1)
	regSetDword(uninstallKey, "NoRepair", 1)

	if !o.NoLaunch {
		c := hidden(exePath("rdl-tray.exe"))
		c.SysProcAttr.CreationFlags |= detachedProcess
		if err := c.Start(); err != nil {
			fmt.Fprintf(w, "Could not start the tray app: %v (start it from the Start menu)\n", err)
		} else {
			go c.Wait()
			fmt.Fprintln(w, "Started rdl: look for its icon in the tray (click ^ next to the clock if it is hidden).")
		}
	}
	return nil
}

// Uninstall stops rdl and removes what Install added. Your settings,
// downloads and unfinished downloads are not touched.
func Uninstall(w io.Writer) error {
	dir := Dir() // read before the "Apps" entry (which remembers it) is removed
	if !fileExists(exePath("rdl.exe")) && !Autostart() && !fileExists(startMenuLink()) {
		fmt.Fprintln(w, "rdl was not installed with `rdl install`; nothing to remove.")
		return nil
	}
	if tray.CloseRunning() {
		fmt.Fprintln(w, "Closed the tray app.")
	}
	if exe := exePath("rdl.exe"); fileExists(exe) {
		hidden(exe, "serve", "--stop").Run()
	}
	SetAutostart(false)
	regDeleteKey(uninstallKey)
	os.Remove(startMenuLink())
	if _, err := editPath(false, dir); err != nil {
		fmt.Fprintf(w, "Could not remove it from PATH: %v\n", err)
	}
	hidden("schtasks", "/Delete", "/TN", "rdl", "/F").Run()
	fmt.Fprintf(w, "Removed the shortcut, the start at login entry and the PATH entry.\nDeleting %s in a moment.\n", dir)
	fmt.Fprintln(w, "Your settings and downloads stay. To remove settings too, delete `rdl config path`'s folder and %LOCALAPPDATA%\\rdl.")
	// The running rdl.exe cannot delete itself: let a separate shell do it after we exit.
	c := hidden("cmd.exe")
	// Go would escape the quotes in a way cmd does not read: give the exact command line.
	c.SysProcAttr.CmdLine = `cmd.exe /D /C "ping -n 3 127.0.0.1 >nul & rmdir /s /q "` + dir + `""`
	c.SysProcAttr.CreationFlags |= detachedProcess
	return c.Start()
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// TrayPath is the installed tray app.
// AppPath is the desktop window (rdl-app.exe) when it is installed, else "".
func AppPath() string {
	if p := exePath("rdl-app.exe"); fileExists(p) {
		return p
	}
	return ""
}

func TrayPath() string { return exePath("rdl-tray.exe") }

// StopTray closes the running tray app and waits (a few seconds) until it
// is gone. It reports whether one was running.
func StopTray() bool {
	if !tray.CloseRunning() {
		return false
	}
	for i := 0; i < 50 && tray.Running(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

// StartTray starts the installed tray app (it starts the service).
func StartTray() error {
	c := hidden(TrayPath())
	c.SysProcAttr.CreationFlags |= detachedProcess
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
