package nativehost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManifests(t *testing.T) {
	var c map[string]any
	if err := json.Unmarshal(ChromeManifest("/opt/rdl/rdl", "abcdefghijklmnopabcdefghijklmnop"), &c); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "com.lintlab.rdl", "description": "rdl download manager", "path": "/opt/rdl/rdl", "type": "stdio",
		"allowed_origins": []any{"chrome-extension://" + ChromeExtensionID + "/", "chrome-extension://abcdefghijklmnopabcdefghijklmnop/"},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("chrome: %v", c)
	}
	var f map[string]any
	json.Unmarshal(FirefoxManifest(`C:\Program Files\rdl\rdl.exe`), &f)
	want = map[string]any{
		"name": "com.lintlab.rdl", "description": "rdl download manager", "path": `C:\Program Files\rdl\rdl.exe`, "type": "stdio",
		"allowed_extensions": []any{"rdl@lintlab"},
	}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("firefox: %v", f)
	}
}

func TestLinuxPaths(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "bin", "rdl") // absolute on every OS
	in := Installer{GOOS: "linux", Home: home, Exe: exe}
	// Only Chrome when no other browser profile exists.
	files := func() []string {
		var out []string
		for _, tg := range in.Targets() {
			out = append(out, strings.TrimPrefix(filepath.ToSlash(tg.File), filepath.ToSlash(home)))
		}
		return out
	}
	if got := files(); !reflect.DeepEqual(got, []string{"/.config/google-chrome/NativeMessagingHosts/com.lintlab.rdl.json"}) {
		t.Fatalf("bare home: %v", got)
	}
	for _, d := range []string{".config/chromium", ".config/BraveSoftware/Brave-Browser", ".config/microsoft-edge", ".mozilla"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	want := []string{
		"/.config/google-chrome/NativeMessagingHosts/com.lintlab.rdl.json",
		"/.config/chromium/NativeMessagingHosts/com.lintlab.rdl.json",
		"/.config/BraveSoftware/Brave-Browser/NativeMessagingHosts/com.lintlab.rdl.json",
		"/.config/microsoft-edge/NativeMessagingHosts/com.lintlab.rdl.json",
		"/.mozilla/native-messaging-hosts/com.lintlab.rdl.json",
	}
	if got := files(); !reflect.DeepEqual(got, want) {
		t.Fatalf("all browsers: %v", got)
	}
	lines, err := in.Install()
	if err != nil || len(lines) != 5 {
		t.Fatalf("install: %v %v", lines, err)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".mozilla/native-messaging-hosts/com.lintlab.rdl.json"))
	if !strings.Contains(string(b), "allowed_extensions") {
		t.Fatalf("firefox manifest: %s", b)
	}
	b, _ = os.ReadFile(filepath.Join(home, ".config/microsoft-edge/NativeMessagingHosts/com.lintlab.rdl.json"))
	if !strings.Contains(string(b), ChromeExtensionID) {
		t.Fatalf("edge manifest: %s", b)
	}
	for _, l := range in.Status() {
		if !strings.Contains(l, "installed ") {
			t.Fatalf("status: %s", l)
		}
	}
	other := in
	other.Exe = filepath.Join(home, "elsewhere", "rdl")
	if st := other.Status(); !strings.Contains(st[0], "points to another rdl: "+exe) {
		t.Fatalf("status with another exe: %v", st)
	}
	if _, err := in.Uninstall(); err != nil {
		t.Fatal(err)
	}
	for _, l := range in.Status() {
		if !strings.Contains(l, "not installed") {
			t.Fatalf("after uninstall: %s", l)
		}
	}
	if _, err := (Installer{GOOS: "linux", Home: home, Exe: "rdl"}).Install(); err == nil {
		t.Fatal("relative exe accepted")
	}
}

func TestMacPaths(t *testing.T) {
	home := t.TempDir()
	in := Installer{GOOS: "darwin", Home: home, Exe: "/usr/local/bin/rdl"}
	os.MkdirAll(filepath.Join(home, "Library/Application Support/Firefox"), 0o755)
	tg := in.Targets()
	if len(tg) != 2 || !strings.HasSuffix(filepath.ToSlash(tg[0].File), "Library/Application Support/Google/Chrome/NativeMessagingHosts/com.lintlab.rdl.json") ||
		!strings.HasSuffix(filepath.ToSlash(tg[1].File), "Library/Application Support/Mozilla/NativeMessagingHosts/com.lintlab.rdl.json") || !tg[1].Firefox {
		t.Fatalf("mac targets: %+v", tg)
	}
}

func TestWindowsRegistryArgs(t *testing.T) {
	cfg := t.TempDir()
	var calls [][]string
	in := Installer{GOOS: "windows", ConfigDir: cfg, Exe: filepath.Join(cfg, "rdl.exe"),
		Run: func(name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			return nil, nil
		}}
	if !filepath.IsAbs(in.Exe) {
		t.Skip("needs an absolute temp path")
	}
	if _, err := in.Install(); err != nil {
		t.Fatal(err)
	}
	chrome := filepath.Join(cfg, "browser", "com.lintlab.rdl.json")
	ff := filepath.Join(cfg, "browser", "com.lintlab.rdl.firefox.json")
	want := [][]string{
		{"reg", "add", `HKCU\Software\Google\Chrome\NativeMessagingHosts\com.lintlab.rdl`, "/ve", "/t", "REG_SZ", "/d", chrome, "/f"},
		{"reg", "add", `HKCU\Software\Chromium\NativeMessagingHosts\com.lintlab.rdl`, "/ve", "/t", "REG_SZ", "/d", chrome, "/f"},
		{"reg", "add", `HKCU\Software\Microsoft\Edge\NativeMessagingHosts\com.lintlab.rdl`, "/ve", "/t", "REG_SZ", "/d", chrome, "/f"},
		{"reg", "add", `HKCU\Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\com.lintlab.rdl`, "/ve", "/t", "REG_SZ", "/d", chrome, "/f"},
		{"reg", "add", `HKCU\Software\Mozilla\NativeMessagingHosts\com.lintlab.rdl`, "/ve", "/t", "REG_SZ", "/d", ff, "/f"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("reg calls:\n%q\nwant\n%q", calls, want)
	}
	var m map[string]any
	b, _ := os.ReadFile(ff)
	json.Unmarshal(b, &m)
	if m["path"] != in.Exe || m["allowed_extensions"] == nil {
		t.Fatalf("firefox manifest: %s", b)
	}
	calls = nil
	in.Status()
	if len(calls) != 5 || calls[0][1] != "query" || calls[0][3] != "/ve" {
		t.Fatalf("status calls: %q", calls)
	}
	calls = nil
	if _, err := in.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 5 || !reflect.DeepEqual(calls[4], []string{"reg", "delete", `HKCU\Software\Mozilla\NativeMessagingHosts\com.lintlab.rdl`, "/f"}) {
		t.Fatalf("uninstall calls: %q", calls)
	}
	if _, err := os.Stat(chrome); !os.IsNotExist(err) {
		t.Fatal("manifest not removed")
	}
}
