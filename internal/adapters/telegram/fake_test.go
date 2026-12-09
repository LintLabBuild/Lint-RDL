package telegram

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsawZ"

// call is one request the fake Bot API server received.
type call struct {
	Method string
	P      map[string]any
	At     time.Time
}

func (c call) text() string { s, _ := c.P["text"].(string); return s }

func (c call) chat() int64 { n, _ := c.P["chat_id"].(float64); return int64(n) }

// buttons returns the inline keyboard's buttons as text -> callback data.
func (c call) buttons() map[string]string {
	out := map[string]string{}
	rm, _ := c.P["reply_markup"].(map[string]any)
	rows, _ := rm["inline_keyboard"].([]any)
	for _, r := range rows {
		for _, b := range r.([]any) {
			bm := b.(map[string]any)
			out[bm["text"].(string)] = bm["callback_data"].(string)
		}
	}
	return out
}

// fakeTG is a fake Bot API server: getUpdates long-polls with offsets;
// sendMessage, editMessageText and answerCallbackQuery are recorded.
type fakeTG struct {
	*httptest.Server
	t *testing.T

	mu      sync.Mutex
	queue   []Update
	nextUp  int64
	nextMsg int64
	calls   []call
	polls   int
	// fail answers the next calls of a method with this error JSON.
	fail map[string][]string
	wake chan struct{}
}

func newFakeTG(t *testing.T) *fakeTG {
	f := &fakeTG{t: t, nextUp: 100, nextMsg: 1000, fail: map[string][]string{}, wake: make(chan struct{}, 1)}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeTG) serve(w http.ResponseWriter, r *http.Request) {
	prefix := "/bot" + testToken + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		w.WriteHeader(404)
		fmt.Fprint(w, `{"ok":false,"error_code":404,"description":"Not Found"}`)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	var p map[string]any
	json.NewDecoder(r.Body).Decode(&p)
	f.mu.Lock()
	if q := f.fail[method]; len(q) > 0 {
		f.fail[method] = q[1:]
		f.calls = append(f.calls, call{Method: method + ":failed", P: p, At: time.Now()})
		f.mu.Unlock()
		w.WriteHeader(429)
		fmt.Fprint(w, q[0])
		return
	}
	f.mu.Unlock()
	ok := func(v any) {
		b, _ := json.Marshal(map[string]any{"ok": true, "result": v})
		w.Write(b)
	}
	switch method {
	case "getUpdates":
		off := int64(p["offset"].(float64))
		wait := time.Duration(p["timeout"].(float64)) * time.Second
		deadline := time.After(wait)
		for {
			f.mu.Lock()
			f.polls++
			var out []Update
			keep := f.queue[:0]
			for _, u := range f.queue {
				if u.UpdateID >= off {
					keep = append(keep, u)
					out = append(out, u)
				}
			}
			f.queue = keep
			f.mu.Unlock()
			if len(out) > 0 {
				ok(out)
				return
			}
			select {
			case <-f.wake:
			case <-deadline:
				ok([]Update{})
				return
			case <-r.Context().Done():
				return
			}
		}
	case "sendMessage":
		f.mu.Lock()
		f.nextMsg++
		id := f.nextMsg
		f.calls = append(f.calls, call{Method: method, P: p, At: time.Now()})
		f.mu.Unlock()
		ok(map[string]any{"message_id": id, "chat": map[string]any{"id": p["chat_id"], "type": "private"}})
	case "editMessageText", "answerCallbackQuery":
		f.mu.Lock()
		f.calls = append(f.calls, call{Method: method, P: p, At: time.Now()})
		f.mu.Unlock()
		ok(true)
	case "getMe":
		ok(User{ID: 123456789, IsBot: true, FirstName: "rdl", Username: "rdl_test_bot"})
	default:
		w.WriteHeader(400)
		fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":"unknown method %s"}`, method)
	}
}

func (f *fakeTG) push(u Update) {
	f.mu.Lock()
	f.nextUp++
	u.UpdateID = f.nextUp
	f.queue = append(f.queue, u)
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// say sends a text message from user in chat (chat type "private" when
// chat == user, else "group").
func (f *fakeTG) say(user, chat int64, text string) {
	typ := "private"
	if chat != user {
		typ = "group"
	}
	f.push(Update{Message: &Message{MessageID: 1, From: &User{ID: user, FirstName: "U", Username: fmt.Sprintf("u%d", user)},
		Chat: Chat{ID: chat, Type: typ}, Text: text}})
}

// tap presses an inline button.
func (f *fakeTG) tap(user int64, data string, msg int64) {
	f.push(Update{CallbackQuery: &CallbackQuery{ID: fmt.Sprintf("cb%d", time.Now().UnixNano()), From: User{ID: user},
		Message: &Message{MessageID: msg, Chat: Chat{ID: user, Type: "private"}}, Data: data}})
}

func (f *fakeTG) snapshot() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

// waitFor waits for a call after index from that matches.
func (f *fakeTG) waitFor(from int, what string, match func(call) bool) (call, int) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		cs := f.snapshot()
		for i := from; i < len(cs); i++ {
			if match(cs[i]) {
				return cs[i], i
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no %s; calls:\n%s", what, f.dump())
	return call{}, 0
}

func (f *fakeTG) dump() string {
	var b strings.Builder
	for i, c := range f.snapshot() {
		fmt.Fprintf(&b, "%d %s chat=%d text=%q buttons=%v\n", i, c.Method, c.chat(), c.text(), c.buttons())
	}
	return b.String()
}

// quiet asserts no message or edit arrives within d after index from.
func (f *fakeTG) quiet(from int, d time.Duration) {
	f.t.Helper()
	time.Sleep(d)
	if cs := f.snapshot(); len(cs) > from {
		f.t.Fatalf("expected no calls, got:\n%s", f.dump())
	}
}

func (f *fakeTG) count() int { return len(f.snapshot()) }

// pollsSoFar returns how often getUpdates looped.
func (f *fakeTG) pollsSoFar() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.polls
}
