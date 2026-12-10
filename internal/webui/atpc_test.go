package webui

import (
	"net/http"
	"strings"
	"testing"
)

// Owner rights come from the secret in a link made at the PC, not from the
// request's address or headers.

func atPC(t *testing.T, f *fx, c *http.Cookie, mod func(*http.Request)) string {
	t.Helper()
	r := req("GET", "/session", "")
	r.RemoteAddr = "127.0.0.1:50000"
	r.AddCookie(c)
	if mod != nil {
		mod(r)
	}
	return f.do(r).Body.String()
}

// A session opened with the PC's own link (LoginLink("")) is at the PC, and
// stays so whatever the request looks like: no header or address guessing,
// so a TCP forward that looks local gives nothing without the link.
func TestSessionAtPC(t *testing.T) {
	f := newFx(t)
	f.setTestPassword(t, "correct horse battery")
	c, _ := f.login(t) // LoginLink("") = made at the PC
	if b := atPC(t, f, c, nil); !strings.Contains(b, `"at_pc":true`) {
		t.Errorf("owner link: %s", b)
	}
	if b := atPC(t, f, c, func(r *http.Request) { r.RemoteAddr = "203.0.113.9:1" }); !strings.Contains(b, `"at_pc":true`) {
		t.Errorf("owner link, other address: %s", b)
	}
}

// Password sign-in and tunnel links never give owner rights, even from a
// loopback address with a local host name (the TCP-forward case).
func TestNotAtPCWithoutSecret(t *testing.T) {
	f := newFx(t)
	f.setTestPassword(t, "correct horse battery")
	for name, mk := range map[string]func() *http.Request{
		"password": func() *http.Request {
			return req("POST", "/login", `{"password":"correct horse battery"}`)
		},
		"tunnel link": func() *http.Request {
			link, err := f.h.LoginLink("rdl.example.ts.net")
			if err != nil {
				t.Fatal(err)
			}
			return codeReq(link)
		},
	} {
		r := mk()
		r.RemoteAddr = "127.0.0.1:50000"
		if name == "tunnel link" {
			r.Header.Set("Origin", "https://rdl.example.ts.net")
		}
		w := f.do(r)
		var c *http.Cookie
		for _, x := range w.Result().Cookies() {
			c = x
		}
		if w.Code != 200 || c == nil {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		if b := atPC(t, f, c, nil); !strings.Contains(b, `"at_pc":false`) {
			t.Errorf("%s: %s", name, b)
		}
	}
}

// The owner mark follows the link: one-time, and only the PC's link has it.
func TestCodesOwnerMark(t *testing.T) {
	var c Codes
	own, _ := c.Issue(true)
	oth, _ := c.Issue(false)
	if ok, owner := c.Use(oth); !ok || owner {
		t.Errorf("tunnel code: ok=%v owner=%v", ok, owner)
	}
	if ok, owner := c.Use(own); !ok || !owner {
		t.Errorf("PC code: ok=%v owner=%v", ok, owner)
	}
	if ok, owner := c.Use(own); ok || owner {
		t.Error("PC code worked twice")
	}
	if ok, owner := c.Use("nope"); ok || owner {
		t.Error("unknown code accepted")
	}
}
