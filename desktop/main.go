// Command rdl-app is the rdl desktop window: a real app window (Wails, using
// the system WebView2 on Windows) that shows the same web UI as `rdl serve`.
//
// It lives in its own Go module (desktop/) so the normal build and CI of the
// command-line tool do not need Wails or a C toolchain.
//
// The window asks the running service for a one-time sign-in link and opens
// it inside the window; if the service is not running it starts it first.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/install"
)

//go:embed frontend
var assets embed.FS

// App is bound to the splash page's script.
type App struct{ rdl string }

// rdlPath finds rdl next to this program, else in the install folder.
func rdlPath() string {
	name := "rdl"
	if os.PathSeparator == '\\' {
		name = "rdl.exe"
	}
	if self, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(self), name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(install.Dir(), name)
}

// LoginURL returns a one-time sign-in link for the web UI, starting the
// service if it is not running.
func (a *App) LoginURL() (string, error) {
	started := false
	var last error
	for i := 0; i < 20; i++ {
		u, err := link()
		if err == nil {
			return u, nil
		}
		last = err
		if !started {
			started = true
			c := exec.Command(a.rdl, "serve")
			hide(c)
			if err := c.Start(); err != nil {
				return "", fmt.Errorf("could not start rdl (%s): %v", a.rdl, err)
			}
			go c.Wait()
		}
		time.Sleep(time.Second)
	}
	return "", fmt.Errorf("rdl did not start: %v (is web.enabled on? run `rdl config set web.enabled true`)", last)
}

func link() (string, error) {
	cl, err := client.Find(config.StateDir())
	if err != nil {
		return "", err
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := cl.WebLink(ctx, "")
	if err != nil {
		return "", err
	}
	if u == "" {
		return "", errors.New("empty link")
	}
	return u, nil
}

func main() {
	app := &App{rdl: rdlPath()}
	err := wails.Run(&options.App{
		Title:     "rdl",
		Width:     1100,
		Height:    760,
		MinWidth:  420,
		MinHeight: 480,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 15, G: 23, B: 42, A: 1},
		Bind:             []any{app},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			Theme:                windows.SystemDefault,
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "rdl-app:", err)
		os.Exit(1)
	}
}
