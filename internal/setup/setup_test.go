package setup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/telegram"
	"github.com/lintlabbuild/lint-rdl/internal/api"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/netif"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/state"
	"github.com/lintlabbuild/lint-rdl/internal/torrent"
	"github.com/lintlabbuild/lint-rdl/internal/webui"
)

const (
	tgToken    = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsawZ"
	webPass    = "correct horse battery staple"
	torrentPw  = "torrent-pass-Zq81x"
	pairCode   = "PAIRCODE-7Gx2"
	exePath    = "/opt/rdl-test/bin/rdl"
	tunnelHost = "rdl.example.ts.net"
)

var cliOwner = command.Identity{ID: "cli:me", Via: "cli", Role: command.RoleOwner}

type fx struct {
	cfgPath, cfgDir, stateDir, root string
	runner                          *Runner
	disp                            *command.Dispatcher
	h                               *webui.Handler
	local                           *api.Server // the socket API (bearer token)
	token                           string
	cookie                          *http.Cookie
	csrf                            string
	remoteCookie                    *http.Cookie
	remoteCSRF                      string
}

func newFx(t *testing.T) *fx {
	t.Helper()
	// On Windows the temp dir lives under %LOCALAPPDATA%, which rdl protects
	// on purpose. Point the profile variables at an unrelated folder so test
	// save folders are not mistaken for protected ones.
	fake := t.TempDir()
	t.Setenv("USERPROFILE", fake)
	t.Setenv("LOCALAPPDATA", filepath.Join(fake, "AppData", "Local"))
	t.Setenv("APPDATA", filepath.Join(fake, "AppData", "Roaming"))
	f := &fx{cfgDir: t.TempDir(), stateDir: t.TempDir(), root: t.TempDir(), token: "test-token"}
	f.cfgPath = filepath.Join(f.cfgDir, "config.yaml")
	cfg, err := config.Parse("roots:\n  - "+strings.ReplaceAll(f.root, `\`, `\\`)+"\n", f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Roots = []string{f.root}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	running, _ := config.Load(f.cfgPath)
	f.runner = &Runner{
		Load:       func() (*config.Config, error) { return config.Load(f.cfgPath) },
		ConfigDir:  f.cfgDir,
		StateDir:   f.stateDir,
		Running:    running,
		TelegramMe: func(context.Context, *config.Config, string) (string, error) { return "test_bot", nil },
		Pair: func() func(command.Role) (string, time.Time, error) {
			return func(command.Role) (string, time.Time, error) { return pairCode, time.Now().Add(5 * time.Minute), nil }
		},
		Exe: exePath,
		NetList: func() ([]netif.Iface, error) {
			return []netif.Iface{{Name: "eth-test0", Index: 2, Up: true, DefaultRoute: netif.Yes,
				Addrs: []netip.Addr{netip.MustParseAddr("192.168.77.5")}}}, nil
		},
		Autostart:    func() (bool, bool) { return true, false },
		AutostartSet: func(bool) (string, error) { return "ok", nil },
		BrowserSet:   func(bool) ([]string, error) { return nil, nil },
		Browser:      func() []string { return []string{"chrome          installed /home/me/.config/chrome/rdl.json"} },
	}
	j, err := state.OpenJournal(filepath.Join(f.stateDir, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	audit, err := state.OpenAudit(filepath.Join(f.stateDir, "audit.log"), 0)
	if err != nil {
		t.Fatal(err)
	}
	m, err := engine.New(engine.Options{URLPolicy: &policy.URLPolicy{}, Paths: &policy.PathPolicy{Roots: []string{f.root}}, Journal: j, Disk: &policy.DiskGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	f.disp = &command.Dispatcher{M: m, Audit: audit, Setup: f.runner}
	f.local = &api.Server{D: f.disp, Auth: []api.Authenticator{api.TokenAuth{Token: f.token, Owner: cliOwner}}}
	sessions := &api.Sessions{}
	wapi := &api.Server{D: f.disp, Auth: []api.Authenticator{api.SessionAuth{Store: sessions, Owner: api.WebOwner}}, NoStop: true}
	f.h = &webui.Handler{Bind: "127.0.0.1:8765", Hosts: []string{tunnelHost}, API: wapi, Sessions: sessions,
		Passwords: webui.NewPasswords(f.cfgDir)}
	// Sign in once (a login link from the PC).
	link, err := f.h.LoginLink("")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(link, "/login?code=")
	r := httptest.NewRequest("POST", "/login", strings.NewReader(`{"code":"`+link[i+len("/login?code="):]+`"}`))
	r.Host, r.RemoteAddr = "127.0.0.1:8765", "127.0.0.1:40000"
	r.Header.Set("Origin", "http://127.0.0.1:8765")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == api.SessionCookie {
			f.cookie = c
		}
	}
	if f.cookie == nil {
		t.Fatalf("no session: %d %s", w.Code, w.Body)
	}
	ss, _ := sessions.Get(f.cookie.Value)
	f.csrf = ss.CSRF
	if !ss.Owner {
		t.Fatal("a link made at the PC did not open an owner session")
	}
	// A second session, opened without the PC's secret (password or tunnel
	// link): what every "remote" request below carries.
	rs, err := sessions.NewWith(false)
	if err != nil {
		t.Fatal(err)
	}
	f.remoteCookie = &http.Cookie{Name: api.SessionCookie, Value: rs.ID}
	f.remoteCSRF = rs.CSRF
	return f
}

// where is how a forged web request reaches rdl.
type where struct {
	name         string
	remote, host string
	hdr          map[string]string
}

var atThePC = where{name: "at the PC", remote: "127.0.0.1:40000", host: "127.0.0.1:8765"}

// remotes are the ways a request comes through a tunnel or from another
// device. Each carries a valid session cookie, CSRF token and Origin: an
// attacker (or a curious owner) who knows exactly what the page sends.
var remotes = []where{
	{name: "tailscale serve", remote: "127.0.0.1:40000", host: tunnelHost, hdr: map[string]string{"Tailscale-User-Login": "me@example.com", "X-Forwarded-For": "100.64.0.7"}},
	{name: "proxy that rewrites the host to 127.0.0.1", remote: "127.0.0.1:40000", host: "127.0.0.1:8765", hdr: map[string]string{"X-Forwarded-For": "203.0.113.9"}},
	{name: "tunnel name without headers", remote: "127.0.0.1:40000", host: tunnelHost},
	{name: "another device", remote: "192.168.1.30:40000", host: "127.0.0.1:8765"},
	{name: "cloudflare", remote: "127.0.0.1:40000", host: tunnelHost, hdr: map[string]string{"CF-Connecting-IP": "203.0.113.9"}},
}

func (f *fx) web(t *testing.T, at where, name string, args []string, flags map[string]string) command.Result {
	t.Helper()
	body, _ := json.Marshal(api.CommandRequest{Name: name, Args: args, Flags: flags})
	r := httptest.NewRequest("POST", "/v1/command", strings.NewReader(string(body)))
	r.RemoteAddr, r.Host = at.remote, at.host
	scheme := "http://"
	if at.host == tunnelHost {
		scheme = "https://"
	}
	r.Header.Set("Origin", scheme+at.host)
	r.Header.Set("Content-Type", "application/json")
	if at.name == atThePC.name {
		r.Header.Set(api.HeaderCSRF, f.csrf)
		r.AddCookie(f.cookie)
	} else {
		r.Header.Set(api.HeaderCSRF, f.remoteCSRF)
		r.AddCookie(f.remoteCookie)
	}
	for k, v := range at.hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s %v from %s: HTTP %d %s", name, args, at.name, w.Code, w.Body)
	}
	var res command.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func (f *fx) cmd(t *testing.T, at where, action string, a ...string) command.Result {
	t.Helper()
	args, flags := f.argsFor(action, a)
	return f.web(t, at, "setup", args, flags)
}

// argsFor returns plausible arguments for every action (the test works
// for an action missing here too: it then runs without arguments).
func (f *fx) argsFor(action string, extra []string) ([]string, map[string]string) {
	newDir := filepath.Join(f.root, "Added")
	os.MkdirAll(newDir, 0o755)
	tab := map[string]struct {
		args  []string
		flags map[string]string
	}{
		"web-password":    {flags: map[string]string{"password": webPass}},
		"web-hosts":       {args: []string{"phone.example.ts.net"}},
		"telegram-token":  {flags: map[string]string{"token": tgToken}},
		"telegram-pair":   {flags: map[string]string{"role": "user"}},
		"telegram-unpair": {args: []string{"all"}},
		"torrent-test":    {flags: map[string]string{"client": "qbittorrent", "url": "http://127.0.0.1:1", "user": "admin", "password": torrentPw}},
		"torrent-save":    {flags: map[string]string{"client": "qbittorrent", "url": "http://127.0.0.1:1", "user": "admin", "password": torrentPw}},
		"roots-add":       {args: []string{newDir}},
		"roots-remove":    {args: []string{newDir}},
		"deny-add":        {args: []string{filepath.Join(f.root, "Private")}},
		"deny-remove":     {args: []string{filepath.Join(f.root, "Private")}},
		"segments":        {args: []string{"4"}},
		"interfaces":      {args: []string{"auto"}},
	}
	e := tab[action]
	args := append([]string{action}, e.args...)
	if len(extra) > 0 {
		args = append([]string{action}, extra...)
	}
	return args, e.flags
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

// Every setup action except "status" is refused for a remote web request,
// however well-formed, and works at the PC. The table is setup.Actions():
// a new action is covered (and refused remotely) without touching this
// test.
func TestAtPCActionsRefusedRemotely(t *testing.T) {
	f := newFx(t)
	if err := webui.NewPasswords(f.cfgDir).Set("tunnel-password-1"); err != nil { // tunnels need one
		t.Fatal(err)
	}
	cfgBefore := readFile(f.cfgPath)
	pwBefore := readFile(filepath.Join(f.cfgDir, webui.PasswordFile))
	var atPCOnly []string
	for _, a := range Actions() {
		if !command.SetupRemoteActions[a] {
			atPCOnly = append(atPCOnly, a)
		}
	}
	if len(atPCOnly) < 15 {
		t.Fatalf("only %d at-the-PC actions: %v", len(atPCOnly), atPCOnly)
	}
	for _, a := range atPCOnly {
		for _, rw := range remotes {
			res := f.cmd(t, rw, a)
			if res.OK || !strings.Contains(res.Message, command.ErrNotAtPC.Error()) {
				t.Errorf("%s from %s: ok=%v %q", a, rw.name, res.OK, res.Message)
			}
		}
		// The runner refuses too, even if a caller forgot the dispatcher.
		args, flags := f.argsFor(a, nil)
		if res := f.runner.RunSetup(context.Background(), command.Command{Name: "setup", Args: args, Flags: flags, Identity: api.WebOwner}, false); res.OK {
			t.Errorf("runner ran %s for a remote caller", a)
		}
	}
	// Nothing changed.
	if readFile(f.cfgPath) != cfgBefore {
		t.Error("a remote request changed config.yaml")
	}
	if readFile(filepath.Join(f.cfgDir, webui.PasswordFile)) != pwBefore {
		t.Error("a remote request changed the web password")
	}
	if _, ok, _ := telegram.LoadToken(f.cfgDir); ok {
		t.Error("a remote request stored a Telegram token")
	}
	// Refusals are in the audit log, by action.
	audit := readFile(filepath.Join(f.stateDir, "audit.log"))
	for _, a := range atPCOnly {
		if !strings.Contains(audit, `"command":"setup `+a+`"`) {
			t.Errorf("refused %s not in the audit log", a)
		}
	}
	// Status is fine from anywhere.
	for _, rw := range remotes {
		if res := f.cmd(t, rw, "status"); !res.OK {
			t.Errorf("status from %s: %s", rw.name, res.Message)
		}
	}
	// At the PC the same requests are not refused for where they come from.
	for _, a := range atPCOnly {
		res := f.cmd(t, atThePC, a)
		if strings.Contains(res.Message, command.ErrNotAtPC.Error()) {
			t.Errorf("%s at the PC refused: %s", a, res.Message)
		}
		switch a {
		case "torrent-test", "torrent-save", "telegram-unpair":
			// No torrent client / nobody paired: an honest error.
		default:
			if !res.OK {
				t.Errorf("%s at the PC: %s", a, res.Message)
			}
		}
	}
	// No secret typed in reached the audit log.
	audit = readFile(filepath.Join(f.stateDir, "audit.log"))
	for _, s := range []string{tgToken, webPass, torrentPw, pairCode} {
		if strings.Contains(audit, s) {
			t.Errorf("audit log contains the secret %q", s)
		}
	}
}

// Other interfaces are never at the PC, even as owner.
func TestOtherInterfacesNotAtPC(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	for _, id := range []command.Identity{
		{ID: "telegram:1", Via: "telegram", Role: command.RoleOwner},
		{ID: "browser:chrome", Via: "browser", Role: command.RoleOwner},
		{ID: "mcp:x", Via: "mcp", Role: command.RoleOwner},
		api.WebOwner, // a web identity without the per-request mark
	} {
		r := f.disp.Dispatch(ctx, command.Command{Name: "setup", Args: []string{"segments", "3"}, Identity: id})
		if r.OK || !strings.Contains(r.Message, command.ErrNotAtPC.Error()) {
			t.Errorf("%s: %v %s", id.ID, r.OK, r.Message)
		}
	}
	if r := f.disp.Dispatch(ctx, command.Command{Name: "setup", Args: []string{"segments", "3"}, Identity: cliOwner}); !r.OK {
		t.Errorf("CLI owner: %s", r.Message)
	}
}

// The agent role and non-owners can't use setup over the local API (the
// socket's handler), not even "status".
func TestSetupRolesOverAPI(t *testing.T) {
	f := newFx(t)
	srv := httptest.NewServer(f.local)
	defer srv.Close()
	call := func(hdr map[string]string, action string) command.Result {
		body := `{"name":"setup","args":["` + action + `"]}`
		r, _ := http.NewRequest("POST", srv.URL+"/v1/command", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+f.token)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var res command.Result
		json.NewDecoder(resp.Body).Decode(&res)
		return res
	}
	for _, hdr := range []map[string]string{
		{api.HeaderRole: "agent", api.HeaderIdentity: "mcp:claude"},
		{api.HeaderRole: "user", api.HeaderIdentity: "browser:chrome"},
		{api.HeaderRole: "user", api.HeaderIdentity: "telegram:99"},
	} {
		for _, a := range []string{"status", "segments", "web-password", "telegram-token"} {
			if r := call(hdr, a); r.OK || !strings.Contains(r.Message, command.ErrDenied.Error()) {
				t.Errorf("%v %s: %v %s", hdr, a, r.OK, r.Message)
			}
		}
	}
	if r := call(nil, "status"); !r.OK {
		t.Errorf("owner CLI status: %s", r.Message)
	}
}

// "setup status" never contains a secret; away from the PC it holds no
// folders, host names, addresses or paths either.
func TestStatusHasNoSecrets(t *testing.T) {
	f := newFx(t)
	if err := webui.NewPasswords(f.cfgDir).Set(webPass); err != nil {
		t.Fatal(err)
	}
	if err := telegram.SaveToken(f.cfgDir, tgToken); err != nil {
		t.Fatal(err)
	}
	if err := torrent.SaveSecret(f.cfgDir, torrentPw); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.Load(f.cfgPath)
	cfg.Torrent.Client, cfg.Torrent.User = "qbittorrent", "torrent-user-x"
	cfg.Web.Hosts = []string{tunnelHost}
	cfg.Deny = []string{filepath.Join(f.root, "Secret-Folder")}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	telegram.OpenStore(f.stateDir).Add(telegram.PairedUser{ID: 4242, Role: command.RoleUser, Name: "@friend_name", Paired: time.Now()})

	local := js(f.cmd(t, atThePC, "status"))
	for _, s := range []string{tgToken, webPass, torrentPw, "pbkdf2"} {
		if strings.Contains(local, s) {
			t.Errorf("status at the PC contains secret %q", s)
		}
	}
	for _, s := range []string{`"password_set":true`, `"token_set":true`, `"paired_count":1`, "@friend_name", exePath, tunnelHost, "eth-test0"} {
		if !strings.Contains(local, s) {
			t.Errorf("status at the PC lacks %q: %s", s, local)
		}
	}
	remote := js(f.cmd(t, remotes[0], "status"))
	for _, s := range []string{tgToken, webPass, torrentPw, "pbkdf2", f.root, strings.Trim(js(f.root), `"`), "Secret-Folder", tunnelHost, "@friend_name", "4242",
		exePath, "torrent-user-x", "127.0.0.1", "192.168.77.5", "eth-test0", "/home/me"} {
		if strings.Contains(remote, s) {
			t.Errorf("remote status contains %q: %s", s, remote)
		}
	}
	for _, s := range []string{`"at_pc":false`, `"password_set":true`, `"token_set":true`, `"paired_count":1`, `"roots_count":1`, `"deny_count":1`} {
		if !strings.Contains(remote, s) {
			t.Errorf("remote status lacks %q", s)
		}
	}
}

// What the actions do at the PC: secrets are stored the CLI's way and
// never come back; a pairing code is returned once and never logged.
func TestActionsAtPC(t *testing.T) {
	f := newFx(t)
	if r := f.cmd(t, atThePC, "web-password"); !r.OK || strings.Contains(r.Message, webPass) {
		t.Fatalf("web-password: %+v", r)
	}
	stored := readFile(filepath.Join(f.cfgDir, webui.PasswordFile))
	if !strings.HasPrefix(stored, "pbkdf2-sha256$") || strings.Contains(stored, webPass) || !webui.VerifyPassword(webPass, stored) {
		t.Errorf("web password stored as %q", stored)
	}
	if r := f.web(t, atThePC, "setup", []string{"web-password"}, map[string]string{"password": "short"}); r.OK {
		t.Error("short password accepted")
	}
	if r := f.web(t, atThePC, "setup", []string{"telegram-token"}, map[string]string{"token": "not-a-token-value"}); r.OK || strings.Contains(r.Message, "not-a-token-value") {
		t.Errorf("bad token: %+v", r)
	}
	if r := f.cmd(t, atThePC, "telegram-token"); !r.OK || !strings.Contains(r.Message, "@test_bot") || strings.Contains(r.Message, tgToken) {
		t.Errorf("telegram-token: %+v", r)
	}
	if tok, ok, _ := telegram.LoadToken(f.cfgDir); !ok || tok != tgToken {
		t.Error("token not stored")
	}
	if st, err := os.Stat(telegram.TokenPath(f.cfgDir)); err == nil && st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("token file mode %v", st.Mode())
	}
	r := f.cmd(t, atThePC, "telegram-pair")
	if !r.OK || strings.Contains(r.Message, pairCode) || !strings.Contains(js(r.Data), "/pair "+pairCode) {
		t.Errorf("telegram-pair: %+v", r)
	}
	if r := f.cmd(t, atThePC, "segments", "6"); !r.OK {
		t.Error(r.Message)
	}
	if r := f.cmd(t, atThePC, "segments", "99"); r.OK {
		t.Error("99 segments accepted")
	}
	if r := f.cmd(t, atThePC, "interfaces", "Wi-Fi", "Ethernet 2"); !r.OK {
		t.Error(r.Message)
	}
	if r := f.cmd(t, atThePC, "roots-add", "relative/folder"); r.OK {
		t.Error("relative folder accepted")
	}
	if r := f.cmd(t, atThePC, "web-hosts", "https://bad/host"); r.OK {
		t.Error("bad host accepted")
	}
	cfg, _ := config.Load(f.cfgPath)
	if cfg.SegmentsPerFile != 6 || cfg.Interfaces != "list" || strings.Join(cfg.InterfaceNames, "|") != "Wi-Fi|Ethernet 2" || !cfg.Telegram.Enabled {
		t.Errorf("config: %d %s %v %v", cfg.SegmentsPerFile, cfg.Interfaces, cfg.InterfaceNames, cfg.Telegram.Enabled)
	}
	st := f.cmd(t, atThePC, "status")
	if !strings.Contains(js(st.Data), `"restart_needed":true`) {
		t.Error("restart not flagged after a config change")
	}
	if r := f.cmd(t, atThePC, "no-such-action"); r.OK {
		t.Error("unknown action ran")
	}
	audit := readFile(filepath.Join(f.stateDir, "audit.log"))
	for _, s := range []string{tgToken, webPass, pairCode} {
		if strings.Contains(audit, s) {
			t.Errorf("audit log contains %q", s)
		}
	}
	if !strings.Contains(audit, `"command":"setup telegram-token"`) {
		t.Error("setup actions not audited")
	}
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestStartAndBrowserActions(t *testing.T) {
	f := newFx(t)
	var autoOn, brOn []bool
	f.runner.AutostartSet = func(on bool) (string, error) { autoOn = append(autoOn, on); return "autostart done", nil }
	f.runner.BrowserSet = func(on bool) ([]string, error) { brOn = append(brOn, on); return []string{"Google Chrome  /x"}, nil }
	ctx := context.Background()
	for _, a := range []string{"autostart-on", "autostart-off", "browser-on", "browser-off"} {
		if res := f.runner.RunSetup(ctx, command.Command{Name: "setup", Args: []string{a}}, true); !res.OK {
			t.Fatalf("%s: %s", a, res.Message)
		}
		// Away from the PC they are refused.
		if res := f.runner.RunSetup(ctx, command.Command{Name: "setup", Args: []string{a}}, false); res.OK || res.Message != command.ErrNotAtPC.Error() {
			t.Fatalf("%s remote: %+v", a, res)
		}
	}
	if len(autoOn) != 2 || !autoOn[0] || autoOn[1] || len(brOn) != 2 || !brOn[0] || brOn[1] {
		t.Fatalf("calls %v %v", autoOn, brOn)
	}
	res := f.runner.RunSetup(ctx, command.Command{Name: "setup", Args: []string{"browser-on"}}, true)
	if !strings.Contains(res.Message, "Google Chrome") {
		t.Fatalf("message %q", res.Message)
	}
	f.runner.AutostartSet, f.runner.BrowserSet = nil, nil
	for _, a := range []string{"autostart-on", "browser-off"} {
		if res := f.runner.RunSetup(ctx, command.Command{Name: "setup", Args: []string{a}}, true); res.OK {
			t.Fatalf("%s with no hook should fail", a)
		}
	}
	f.runner.AutostartSet = func(bool) (string, error) { return "", errors.New("boom") }
	if res := f.runner.RunSetup(ctx, command.Command{Name: "setup", Args: []string{"autostart-on"}}, true); res.OK || res.Message != "boom" {
		t.Fatalf("%+v", res)
	}
}
