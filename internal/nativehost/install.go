package nativehost

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Names and IDs of the host and the extension.
const (
	HostName = "com.lintlab.rdl"
	// ChromeExtensionID is the ID Chrome, Edge and Brave give the extension:
	// it comes from the public "key" in extension/src/manifest.json, so an
	// unpacked (developer) copy always has this ID too.
	ChromeExtensionID = "hifjggkfgfbbhjdkmpljflgoapmllbfn"
	// FirefoxID is browser_specific_settings.gecko.id in the Firefox build.
	FirefoxID = "rdl@lintlab"
)

var extIDRe = regexp.MustCompile(`^[a-p]{32}$`)

// ValidExtensionID reports whether id looks like a Chrome extension ID.
func ValidExtensionID(id string) bool { return extIDRe.MatchString(id) }

// ChromeManifest is the host manifest for Chromium-based browsers.
func ChromeManifest(exe string, ids ...string) []byte {
	origins := []string{"chrome-extension://" + ChromeExtensionID + "/"}
	for _, id := range ids {
		if id != ChromeExtensionID {
			origins = append(origins, "chrome-extension://"+id+"/")
		}
	}
	return mustJSON(map[string]any{
		"name": HostName, "description": "rdl download manager", "path": exe, "type": "stdio",
		"allowed_origins": origins,
	})
}

// FirefoxManifest is the host manifest for Firefox.
func FirefoxManifest(exe string) []byte {
	return mustJSON(map[string]any{
		"name": HostName, "description": "rdl download manager", "path": exe, "type": "stdio",
		"allowed_extensions": []string{FirefoxID},
	})
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// Target is one browser the host is registered with.
type Target struct {
	Browser string // shown to the user
	Firefox bool
	// File is the manifest file written.
	File string
	// RegKey (Windows) is the HKCU key whose default value is File.
	RegKey string
}

// Installer writes and removes the host manifests. Run executes reg.exe
// on Windows (injectable: tests never touch the real registry).
type Installer struct {
	GOOS      string
	Home      string
	ConfigDir string // rdl's config folder: manifests live here on Windows
	Exe       string // absolute path of rdl
	// Dir, if set, installs only the Chrome-style manifest into this
	// NativeMessagingHosts folder (a custom browser profile).
	Dir string
	// ExtraIDs are more allowed Chrome extension IDs (e.g. a store copy).
	ExtraIDs []string
	Run      func(name string, args ...string) ([]byte, error)
}

type browserDir struct {
	name    string
	firefox bool
	marker  string // folder that shows the browser is installed ("" = always)
	dir     string // NativeMessagingHosts folder
}

// Targets lists where manifests go on this OS. On Linux and macOS a
// browser is included only when its profile folder exists; Google Chrome
// always is. On Windows every browser gets a registry key.
func (in Installer) Targets() []Target {
	if in.Dir != "" {
		return []Target{{Browser: "custom folder", File: filepath.Join(in.Dir, HostName+".json")}}
	}
	h := in.Home
	var dirs []browserDir
	switch in.GOOS {
	case "windows":
		chrome := filepath.Join(in.ConfigDir, "browser", HostName+".json")
		ff := filepath.Join(in.ConfigDir, "browser", HostName+".firefox.json")
		key := func(s string) string { return `HKCU\Software\` + s + `\NativeMessagingHosts\` + HostName }
		return []Target{
			{Browser: "Google Chrome", File: chrome, RegKey: key(`Google\Chrome`)},
			{Browser: "Chromium", File: chrome, RegKey: key(`Chromium`)},
			{Browser: "Microsoft Edge", File: chrome, RegKey: key(`Microsoft\Edge`)},
			{Browser: "Brave", File: chrome, RegKey: key(`BraveSoftware\Brave-Browser`)},
			{Browser: "Firefox", Firefox: true, File: ff, RegKey: key(`Mozilla`)},
		}
	case "darwin":
		as := filepath.Join(h, "Library", "Application Support")
		dirs = []browserDir{
			{"Google Chrome", false, "", filepath.Join(as, "Google", "Chrome")},
			{"Chromium", false, filepath.Join(as, "Chromium"), filepath.Join(as, "Chromium")},
			{"Brave", false, filepath.Join(as, "BraveSoftware", "Brave-Browser"), filepath.Join(as, "BraveSoftware", "Brave-Browser")},
			{"Microsoft Edge", false, filepath.Join(as, "Microsoft Edge"), filepath.Join(as, "Microsoft Edge")},
			{"Firefox", true, filepath.Join(as, "Firefox"), filepath.Join(as, "Mozilla")},
		}
	default:
		cfg := filepath.Join(h, ".config")
		dirs = []browserDir{
			{"Google Chrome", false, "", filepath.Join(cfg, "google-chrome")},
			{"Chromium", false, filepath.Join(cfg, "chromium"), filepath.Join(cfg, "chromium")},
			{"Brave", false, filepath.Join(cfg, "BraveSoftware", "Brave-Browser"), filepath.Join(cfg, "BraveSoftware", "Brave-Browser")},
			{"Microsoft Edge", false, filepath.Join(cfg, "microsoft-edge"), filepath.Join(cfg, "microsoft-edge")},
			{"Firefox", true, filepath.Join(h, ".mozilla"), filepath.Join(h, ".mozilla")},
		}
	}
	var out []Target
	for _, d := range dirs {
		if d.marker != "" {
			if fi, err := os.Stat(d.marker); err != nil || !fi.IsDir() {
				continue
			}
		}
		sub := "NativeMessagingHosts"
		if d.firefox && in.GOOS != "darwin" {
			sub = "native-messaging-hosts"
		}
		out = append(out, Target{Browser: d.name, Firefox: d.firefox, File: filepath.Join(d.dir, sub, HostName+".json")})
	}
	return out
}

func (in Installer) manifest(t Target) []byte {
	if t.Firefox {
		return FirefoxManifest(in.Exe)
	}
	return ChromeManifest(in.Exe, in.ExtraIDs...)
}

func (in Installer) reg(args ...string) error {
	if in.Run == nil {
		return errors.New("no command runner")
	}
	out, err := in.Run("reg", args...)
	if err != nil {
		return fmt.Errorf("reg %s: %v %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// RegAddArgs are the reg.exe arguments that register a manifest.
func RegAddArgs(key, file string) []string {
	return []string{"add", key, "/ve", "/t", "REG_SZ", "/d", file, "/f"}
}

// RegDeleteArgs are the reg.exe arguments that unregister it.
func RegDeleteArgs(key string) []string { return []string{"delete", key, "/f"} }

// Install writes every manifest (and registry key on Windows) and returns
// one line per browser.
func (in Installer) Install() ([]string, error) {
	if !filepath.IsAbs(in.Exe) {
		return nil, fmt.Errorf("the rdl path must be absolute: %q", in.Exe)
	}
	for _, id := range in.ExtraIDs {
		if !ValidExtensionID(id) {
			return nil, fmt.Errorf("bad extension ID %q (32 letters a-p)", id)
		}
	}
	var lines []string
	for _, t := range in.Targets() {
		if err := os.MkdirAll(filepath.Dir(t.File), 0o755); err != nil {
			return lines, err
		}
		if err := os.WriteFile(t.File, in.manifest(t), 0o644); err != nil {
			return lines, err
		}
		if t.RegKey != "" {
			if err := in.reg(RegAddArgs(t.RegKey, t.File)...); err != nil {
				return lines, err
			}
			lines = append(lines, fmt.Sprintf("%-15s %s -> %s", t.Browser, t.RegKey, t.File))
			continue
		}
		lines = append(lines, fmt.Sprintf("%-15s %s", t.Browser, t.File))
	}
	return lines, nil
}

// Uninstall removes the manifests and registry keys rdl wrote.
func (in Installer) Uninstall() ([]string, error) {
	var lines []string
	for _, t := range in.Targets() {
		if t.RegKey != "" {
			in.reg(RegDeleteArgs(t.RegKey)...) // a missing key is fine
		}
		err := os.Remove(t.File)
		switch {
		case err == nil:
			lines = append(lines, fmt.Sprintf("%-15s removed %s", t.Browser, t.File))
		case errors.Is(err, os.ErrNotExist):
			if t.RegKey != "" {
				lines = append(lines, fmt.Sprintf("%-15s removed %s", t.Browser, t.RegKey))
			}
		default:
			return lines, err
		}
	}
	return lines, nil
}

// Status says, per browser, whether the manifest is there and points at
// this rdl.
func (in Installer) Status() []string {
	var lines []string
	for _, t := range in.Targets() {
		state := "not installed"
		if b, err := os.ReadFile(t.File); err == nil {
			var m struct {
				Path string `json:"path"`
			}
			switch {
			case json.Unmarshal(b, &m) != nil:
				state = "broken manifest " + t.File
			case m.Path != in.Exe:
				state = "points to another rdl: " + m.Path
			default:
				state = "installed " + t.File
			}
		}
		if t.RegKey != "" && strings.HasPrefix(state, "installed") {
			if err := in.reg("query", t.RegKey, "/ve"); err != nil {
				state = "manifest written, registry key missing (run `rdl browser install`)"
			}
		}
		lines = append(lines, fmt.Sprintf("%-15s %s", t.Browser, state))
	}
	return lines
}
