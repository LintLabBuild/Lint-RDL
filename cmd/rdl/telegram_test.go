package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/telegram"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/service"
)

const tgToken = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsawZ"

// miniTG is a tiny fake Bot API: getMe, getUpdates (long poll) and
// sendMessage (recorded).
type miniTG struct {
	*httptest.Server
	mu    sync.Mutex
	queue []map[string]any
	next  int
	sent  []string
	polls int
}

func newMiniTG(t *testing.T) *miniTG {
	m := &miniTG{next: 1}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, ok := strings.CutPrefix(r.URL.Path, "/bot"+tgToken+"/")
		if !ok {
			w.WriteHeader(401)
			io.WriteString(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
			return
		}
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		reply := func(v any) { json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": v}) }
		switch method {
		case "getMe":
			reply(map[string]any{"id": 123456789, "is_bot": true, "first_name": "rdl", "username": "home_rdl_bot"})
		case "getUpdates":
			off := int(p["offset"].(float64))
			deadline := time.Now().Add(time.Duration(p["timeout"].(float64)) * time.Second)
			for {
				m.mu.Lock()
				m.polls++
				var out []map[string]any
				for _, u := range m.queue {
					if int(u["update_id"].(int)) >= off {
						out = append(out, u)
					}
				}
				m.mu.Unlock()
				if len(out) > 0 || time.Now().After(deadline) || r.Context().Err() != nil {
					if out == nil {
						out = []map[string]any{}
					}
					reply(out)
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		case "sendMessage", "editMessageText":
			m.mu.Lock()
			m.sent = append(m.sent, fmt.Sprint(p["chat_id"])+": "+fmt.Sprint(p["text"]))
			m.next++
			id := m.next
			m.mu.Unlock()
			reply(map[string]any{"message_id": id, "chat": map[string]any{"id": p["chat_id"], "type": "private"}})
		default:
			reply(true)
		}
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *miniTG) say(user int64, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	m.queue = append(m.queue, map[string]any{"update_id": m.next, "message": map[string]any{
		"message_id": 1, "from": map[string]any{"id": user, "first_name": "Phone"}, "chat": map[string]any{"id": user, "type": "private"}, "text": text}})
}

func (m *miniTG) waitSent(t *testing.T, part string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		for _, s := range m.sent {
			if strings.Contains(s, part) {
				m.mu.Unlock()
				return
			}
		}
		m.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t.Fatalf("no message with %q; sent: %q", part, m.sent)
}

func (m *miniTG) sentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func TestTelegramThroughService(t *testing.T) {
	sd, _ := setupEnv(t)
	tg := newMiniTG(t)
	oldBase, oldPoll := telegramAPIBase, telegramPollTimeout
	telegramAPIBase, telegramPollTimeout = tg.URL, time.Second
	t.Cleanup(func() { telegramAPIBase, telegramPollTimeout = oldBase, oldPoll })

	// setup: hidden input, checked with getMe, stored outside config.yaml.
	passwordInput = strings.NewReader("not-a-token\n")
	secretReader = nil
	if out, code := rdl(t, "telegram", "setup"); code == 0 || !strings.Contains(out, "doesn't look like") {
		t.Fatalf("bad token: %d %s", code, out)
	}
	passwordInput = strings.NewReader(tgToken + "\n")
	secretReader = nil
	t.Cleanup(func() { passwordInput = os.Stdin; secretReader = nil })
	out, code := rdl(t, "telegram", "setup")
	if code != 0 || !strings.Contains(out, "@home_rdl_bot") || strings.Contains(out, tgToken) {
		t.Fatalf("setup: %d %s", code, out)
	}
	cfg, _ := loadConfig()
	cfgText, _ := os.ReadFile(cfg.Path())
	if !cfg.Telegram.Enabled || strings.Contains(string(cfgText), "AAHdq") || cfg.Telegram.AllowGroups {
		t.Fatalf("config: %s", cfgText)
	}
	if tok, ok, err := telegram.LoadToken(config.ConfigDir()); !ok || err != nil || tok != tgToken {
		t.Fatalf("stored token: %v %v", ok, err)
	}
	if out, _ := rdl(t, "telegram", "status"); !strings.Contains(out, "token             set") || strings.Contains(out, "AAHdq") {
		t.Fatalf("status: %s", out)
	}
	if out, code := rdl(t, "pair", "telegram"); code == 0 || !strings.Contains(out, "not running") {
		t.Fatalf("pair without service: %d %s", code, out)
	}

	// The service starts the bot.
	var serveErr syncBuf
	served := make(chan int, 1)
	go func() { served <- run([]string{"serve"}, io.Discard, &serveErr) }()
	t.Cleanup(func() {
		if c, err := client.Find(sd); err == nil {
			c.Stop(context.Background())
			c.Close()
			<-served
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(serveErr.String(), "telegram bot running") {
		if time.Now().After(deadline) {
			t.Fatalf("bot did not start:\n%s", serveErr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Pair a phone.
	out, code = rdl(t, "pair", "telegram")
	m := regexp.MustCompile(`/pair (\d{6})`).FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("pair: %d %s", code, out)
	}
	tg.say(555, "/whoami")
	time.Sleep(300 * time.Millisecond)
	if tg.sentCount() != 0 {
		t.Fatal("unpaired user got an answer")
	}
	tg.say(555, "/pair "+m[1])
	tg.waitSent(t, "Paired as user")
	if out, _ := rdl(t, "pair", "list"); !strings.Contains(out, "555") || !strings.Contains(out, "user") {
		t.Fatalf("pair list: %s", out)
	}
	tg.say(555, "/whoami")
	tg.waitSent(t, "telegram:555 via telegram, role user")

	// Unpair works at once, while the service runs.
	if out, code := rdl(t, "unpair", "telegram", "555"); code != 0 {
		t.Fatalf("unpair: %s", out)
	}
	n := tg.sentCount()
	tg.say(555, "/whoami")
	time.Sleep(300 * time.Millisecond)
	if tg.sentCount() != n {
		t.Fatal("unpaired user still answered")
	}

	// Stops cleanly with the service.
	if out, code := rdl(t, "serve", "--stop"); code != 0 {
		t.Fatalf("stop: %s", out)
	}
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return")
	}
	logText, _ := os.ReadFile(filepath.Join(sd, service.LogName))
	all := string(logText) + serveErr.String()
	if strings.Contains(all, tgToken) || strings.Contains(all, m[1]) {
		t.Fatalf("token or pairing code in the log:\n%s", all)
	}

	// disable: off and the token is gone.
	if out, code := rdl(t, "telegram", "disable"); code != 0 || !strings.Contains(out, "disabled") {
		t.Fatalf("disable: %s", out)
	}
	if _, ok, _ := telegram.LoadToken(config.ConfigDir()); ok {
		t.Fatal("token still stored")
	}
	if cfg, _ := loadConfig(); cfg.Telegram.Enabled {
		t.Fatal("still enabled")
	}
}
