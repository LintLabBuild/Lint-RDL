// Command rdl-tray is the Windows tray app for rdl: an icon in the
// notification area that keeps the background service (`rdl serve`)
// running and opens the web UI. It is built without a console window.
//
// Started from a download folder it offers to install rdl first.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/install"
	"github.com/lintlabbuild/lint-rdl/internal/tray"
	"github.com/lintlabbuild/lint-rdl/internal/wizard"
)

var version = "dev"

const (
	idOpen = iota + 1
	idFolder
	idStatus
	idStart
	idAutostart
	idVersion
	idStopQuit
	idQuit

	createNoWindow  = 0x08000000
	detachedProcess = 0x00000008
)

const title = "rdl"

func main() {
	if !install.Installed() {
		offerInstall()
		return
	}
	if tray.AlreadyRunning() {
		return
	}
	t := &app{rdl: filepath.Join(install.Dir(), "rdl.exe")}
	t.run()
}

// offerInstall runs when rdl-tray.exe is started from somewhere else (the
// unzipped download): install, or just start the installed copy.
func offerInstall() {
	inst := filepath.Join(install.Dir(), "rdl-tray.exe")
	if _, err := os.Stat(inst); err == nil {
		c := hiddenCmd(inst)
		c.SysProcAttr.CreationFlags |= detachedProcess
		c.Start()
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	rdl := filepath.Join(filepath.Dir(self), "rdl.exe")
	if len(embeddedRDL) == 0 {
		if _, err := os.Stat(rdl); err != nil {
			tray.MessageBox(title, "rdl.exe was not found next to rdl-tray.exe. Download the rdl setup file again.", false)
			return
		}
	}
	root := ""
	if h, err := os.UserHomeDir(); err == nil {
		root = filepath.Join(h, "Downloads")
	}
	wizard.Run(wizard.Config{
		Title:       "rdl Setup",
		Version:     version,
		DefaultDir:  install.DefaultDir(),
		DefaultRoot: root,
		Install: func(c wizard.Choices) (string, error) {
			return runInstall(self, rdl, c)
		},
		Launch: func() {
			c := hiddenCmd(filepath.Join(install.Dir(), "rdl-tray.exe"))
			c.SysProcAttr.CreationFlags |= detachedProcess
			c.Start()
		},
	})
}

// runInstall puts the programs in place with `rdl install` and the choices
// made in the wizard. The one-file setup first unpacks the command-line
// program and this app into a temporary folder.
func runInstall(self, rdl string, c wizard.Choices) (string, error) {
	if len(embeddedRDL) > 0 {
		tmp, err := os.MkdirTemp("", "rdl-setup-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(tmp)
		me, err := os.ReadFile(self)
		if err == nil {
			err = os.WriteFile(filepath.Join(tmp, "rdl-tray.exe"), me, 0o755)
		}
		if err == nil {
			rdl = filepath.Join(tmp, "rdl.exe")
			err = os.WriteFile(rdl, embeddedRDL, 0o755)
		}
		if err != nil {
			return "", err
		}
	}
	args := []string{"install", "--no-launch", "--dir", c.Dir, "--root", c.Root}
	if !c.StartMenu {
		args = append(args, "--no-startmenu")
	}
	if !c.Path {
		args = append(args, "--no-path")
	}
	if !c.Autostart {
		args = append(args, "--no-autostart")
	}
	out, err := hiddenCmd(rdl, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, err
	}
	return text, nil
}

func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return c
}

type app struct {
	rdl string

	mu         sync.Mutex
	status     string // "running, N jobs" / "not running"
	running    bool
	userStop   bool // the user stopped the service: do not restart it
	lastStart  time.Time
	startError string
}

func (a *app) run() {
	a.status = "starting"
	go a.watch()
	err := tray.Run(tray.Config{
		Tooltip:  a.tooltip,
		Menu:     a.menu,
		OnSelect: a.selected,
		OnOpen:   a.openUI,
		Interval: 3 * time.Second,
	})
	if err != nil {
		tray.MessageBox(title, "The tray icon could not start: "+err.Error(), false)
	}
}

func (a *app) tooltip() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return "rdl - " + a.status
}

// watch checks the service every few seconds and starts it when it is not
// running (unless the user stopped it).
func (a *app) watch() {
	for {
		h, err := func() (string, error) {
			cl, err := client.Find(config.StateDir())
			if err != nil {
				return "", err
			}
			defer cl.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			hl, err := cl.Health(ctx)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("running, %d jobs", hl.Jobs), nil
		}()
		a.mu.Lock()
		a.running = err == nil
		switch {
		case err == nil:
			a.status, a.startError = h, ""
		case a.userStop:
			a.status = "stopped"
		case a.startError != "":
			a.status = "could not start (see rdl-service.log)"
		default:
			a.status = "starting"
		}
		start := err != nil && !a.userStop && time.Since(a.lastStart) > 20*time.Second
		if start {
			a.lastStart = time.Now()
		}
		a.mu.Unlock()
		if start {
			a.startService()
		}
		time.Sleep(3 * time.Second)
	}
}

func (a *app) startService() {
	c := hiddenCmd(a.rdl, "serve")
	c.SysProcAttr.CreationFlags |= detachedProcess
	if err := c.Start(); err != nil {
		a.mu.Lock()
		a.startError = err.Error()
		a.mu.Unlock()
		return
	}
	began := time.Now()
	go func() {
		err := c.Wait()
		// It ended almost at once: the config is not usable (no save folder?).
		if time.Since(began) < 15*time.Second {
			a.mu.Lock()
			if err != nil {
				a.startError = err.Error()
			} else {
				a.startError = "exited"
			}
			a.mu.Unlock()
		}
	}()
}

func (a *app) menu() []tray.Item {
	a.mu.Lock()
	status, running := a.status, a.running
	a.mu.Unlock()
	items := []tray.Item{
		{ID: idOpen, Label: openLabel()},
		{ID: idFolder, Label: "Open downloads folder"},
		{Sep: true},
		{ID: idStatus, Label: "Service: " + status, Disabled: true},
	}
	if !running {
		items = append(items, tray.Item{ID: idStart, Label: "Start the service"})
	}
	items = append(items,
		tray.Item{ID: idAutostart, Label: "Start with Windows", Checked: install.Autostart()},
		tray.Item{Sep: true},
		tray.Item{ID: idVersion, Label: "rdl " + version, Disabled: true},
		tray.Item{ID: idStopQuit, Label: "Stop downloads and quit"},
		tray.Item{ID: idQuit, Label: "Quit tray icon (downloads keep going)"},
	)
	return items
}

func (a *app) selected(id uint32) {
	switch id {
	case idOpen:
		a.openUI()
	case idFolder:
		a.openFolder()
	case idStart:
		a.mu.Lock()
		a.userStop, a.startError, a.lastStart = false, "", time.Now()
		a.mu.Unlock()
		a.startService()
	case idAutostart:
		if err := install.SetAutostart(!install.Autostart()); err != nil {
			tray.MessageBox(title, "Could not change start with Windows: "+err.Error(), false)
		}
	case idStopQuit:
		a.mu.Lock()
		a.userStop = true
		a.mu.Unlock()
		if cl, err := client.Find(config.StateDir()); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cl.Stop(ctx)
			cancel()
			cl.Close()
		}
		tray.Quit()
	case idQuit:
		tray.Quit()
	}
}

// openUI opens the web UI in the default browser with a one-time sign-in
// (`rdl web open`). The service may still be starting: try for a while.
func (a *app) openUI() {
	// The desktop window, when installed, is the nicer way in.
	if p := install.AppPath(); p != "" {
		c := exec.Command(p)
		if c.Start() == nil {
			go c.Wait()
			return
		}
	}
	var out []byte
	var err error
	for i := 0; i < 10; i++ {
		out, err = hiddenCmd(a.rdl, "web", "open").CombinedOutput()
		if err == nil {
			return
		}
		time.Sleep(time.Second)
	}
	msg := strings.TrimSpace(string(out))
	if strings.Contains(msg, "web UI is off") || strings.Contains(msg, "web.enabled") {
		msg += "\n\nTurn the web page on with:  rdl config set web.enabled true"
	}
	tray.MessageBox(title, "Could not open rdl.\n\n"+msg, false)
}

func (a *app) openFolder() {
	path := os.Getenv("RDL_CONFIG")
	if path == "" {
		path = config.DefaultPath()
	}
	cfg, err := config.Load(path)
	if err != nil || len(cfg.Roots) == 0 {
		tray.MessageBox(title, "No save folder is set. Run `rdl setup` in a terminal.", false)
		return
	}
	exec.Command("explorer.exe", cfg.Roots[0]).Start()
}

func openLabel() string {
	if install.AppPath() != "" {
		return "Open rdl window"
	}
	return "Open rdl (web page)"
}
