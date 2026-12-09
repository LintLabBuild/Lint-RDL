package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// DefaultAPIBase is the Bot API host. It is a fixed host, so the bot uses
// a plain HTTP client (not the download policy client).
const DefaultAPIBase = "https://api.telegram.org"

// API is a small Bot API client: JSON over HTTPS, outbound only.
type API struct {
	// Base is the API base URL (DefaultAPIBase; tests use a fake server).
	Base  string
	Token string
	HC    *http.Client
	// MinGap is the smallest gap between two outgoing messages or edits
	// (Telegram allows about 30 per second overall; default 40 ms = 25/s).
	MinGap time.Duration
	// Sleep waits (tests replace it); nil = a timer that stops with ctx.
	Sleep func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	next time.Time
}

// NewHTTPClient returns the client the bot uses: sensible timeouts, the
// rdl proxy if one is configured (else the environment's).
func NewHTTPClient(proxy *url.URL, pollTimeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
	}
	tr.ResponseHeaderTimeout = pollTimeout + 15*time.Second
	tr.MaxIdleConns = 4
	return &http.Client{Transport: tr, Timeout: pollTimeout + 30*time.Second}
}

// APIError is an answer with ok=false.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int // seconds, for 429
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram: %d %s", e.Code, e.Description)
}

// User is a Telegram user.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

// Chat is a Telegram chat.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private | group | supergroup | channel
}

// Message is a Telegram message (only the fields rdl reads).
type Message struct {
	MessageID int64 `json:"message_id"`
	From      *User `json:"from,omitempty"`
	// SenderChat is set when the message was sent on behalf of a chat
	// (anonymous group admin, channel post): such messages are ignored.
	SenderChat *Chat    `json:"sender_chat,omitempty"`
	Chat       Chat     `json:"chat"`
	Text       string   `json:"text,omitempty"`
	ReplyTo    *Message `json:"reply_to_message,omitempty"`
}

// CallbackQuery is a tap on an inline button.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

// Update is one item from getUpdates.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

// Button is an inline keyboard button.
type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

// Keyboard is an inline keyboard (rows of buttons).
type Keyboard [][]Button

func (a *API) sleep(ctx context.Context, d time.Duration) error {
	if a.Sleep != nil {
		return a.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// redact removes the token from an error text (the URL path has it).
func (a *API) redact(s string) string {
	if a.Token != "" {
		s = strings.ReplaceAll(s, a.Token, state.Redacted)
	}
	return state.RedactBotTokens(s)
}

// call runs one method once. The token never leaves this function in an
// error: Go's errors quote the URL, so they are redacted.
func (a *API) call(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	base := a.Base
	if base == "" {
		base = DefaultAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/bot"+a.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New(a.redact(err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")
	hc := a.HC
	if hc == nil {
		hc = NewHTTPClient(nil, 50*time.Second)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New(a.redact(err.Error()))
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r); err != nil {
		return fmt.Errorf("telegram: bad answer to %s (HTTP %d)", method, resp.StatusCode)
	}
	if !r.OK {
		code := r.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{Code: code, Description: a.redact(r.Description), RetryAfter: r.Parameters.RetryAfter}
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// do runs a sending method: it keeps the overall send rate under
// Telegram's limit and, on 429, waits retry_after and tries again (up to
// 3 times).
func (a *API) do(ctx context.Context, method string, params, out any) error {
	for attempt := 0; ; attempt++ {
		if err := a.pace(ctx); err != nil {
			return err
		}
		err := a.call(ctx, method, params, out)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != http.StatusTooManyRequests || attempt >= 3 {
			return err
		}
		wait := time.Duration(max(ae.RetryAfter, 1)) * time.Second
		if wait > 5*time.Minute {
			return err
		}
		if err := a.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// pace spaces sends MinGap apart.
func (a *API) pace(ctx context.Context) error {
	gap := a.MinGap
	if gap == 0 {
		gap = 40 * time.Millisecond
	}
	if gap < 0 {
		return nil
	}
	a.mu.Lock()
	now := time.Now()
	at := a.next
	if at.Before(now) {
		at = now
	}
	a.next = at.Add(gap)
	a.mu.Unlock()
	if d := time.Until(at); d > 0 {
		return a.sleep(ctx, d)
	}
	return nil
}

// GetMe checks the token and returns the bot's own user.
func (a *API) GetMe(ctx context.Context) (User, error) {
	var u User
	err := a.call(ctx, "getMe", map[string]any{}, &u)
	return u, err
}

// GetUpdates long-polls for updates after offset, waiting up to timeout.
func (a *API) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	var ups []Update
	err := a.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": int(timeout / time.Second),
		"allowed_updates": []string{"message", "callback_query"},
	}, &ups)
	return ups, err
}

type sendParams struct {
	ChatID      int64          `json:"chat_id"`
	MessageID   int64          `json:"message_id,omitempty"`
	Text        string         `json:"text"`
	ParseMode   string         `json:"parse_mode"`
	NoPreview   map[string]any `json:"link_preview_options"`
	ReplyMarkup any            `json:"reply_markup,omitempty"`
}

func markup(kb Keyboard) any {
	if kb == nil {
		return nil
	}
	return map[string]any{"inline_keyboard": kb}
}

// Send sends an HTML message and returns its id.
func (a *API) Send(ctx context.Context, chat int64, html string, kb Keyboard) (int64, error) {
	var m Message
	err := a.do(ctx, "sendMessage", sendParams{ChatID: chat, Text: html, ParseMode: "HTML",
		NoPreview: map[string]any{"is_disabled": true}, ReplyMarkup: markup(kb)}, &m)
	return m.MessageID, err
}

// SendForceReply sends a message that asks the user to reply to it.
func (a *API) SendForceReply(ctx context.Context, chat int64, html string) (int64, error) {
	var m Message
	err := a.do(ctx, "sendMessage", sendParams{ChatID: chat, Text: html, ParseMode: "HTML",
		NoPreview: map[string]any{"is_disabled": true}, ReplyMarkup: map[string]any{"force_reply": true}}, &m)
	return m.MessageID, err
}

// Edit replaces a message's text (and keyboard; nil removes it). "message
// is not modified" is not an error.
func (a *API) Edit(ctx context.Context, chat, msg int64, html string, kb Keyboard) error {
	err := a.do(ctx, "editMessageText", sendParams{ChatID: chat, MessageID: msg, Text: html, ParseMode: "HTML",
		NoPreview: map[string]any{"is_disabled": true}, ReplyMarkup: markup(kb)}, nil)
	var ae *APIError
	if errors.As(err, &ae) && strings.Contains(ae.Description, "not modified") {
		return nil
	}
	return err
}

// AnswerCallback acknowledges a button tap (text is a short toast).
func (a *API) AnswerCallback(ctx context.Context, id, text string) error {
	return a.do(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}
