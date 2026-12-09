package state

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactURL(t *testing.T) {
	cases := []struct{ in, want string }{
		// S3 pre-signed link: signature, credential and session token hidden,
		// the harmless parameters kept.
		{"https://b.s3.amazonaws.com/f.bin?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIA%2F2026&X-Amz-Signature=abc123&X-Amz-Security-Token=tok&X-Amz-Expires=300",
			"https://b.s3.amazonaws.com/f.bin?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=REDACTED&X-Amz-Signature=REDACTED&X-Amz-Security-Token=REDACTED&X-Amz-Expires=300"},
		// CloudFront: Policy, Signature, Key-Pair-Id.
		{"https://d.cloudfront.net/a?Policy=p&Signature=s&Key-Pair-Id=k", "https://d.cloudfront.net/a?Policy=REDACTED&Signature=REDACTED&Key-Pair-Id=REDACTED"},
		// GCS.
		{"https://storage.googleapis.com/b/o?X-Goog-Credential=c&X-Goog-Signature=s&X-Goog-Date=d", "https://storage.googleapis.com/b/o?X-Goog-Credential=REDACTED&X-Goog-Signature=REDACTED&X-Goog-Date=d"},
		// Names match case-insensitively; short generic names too.
		{"https://x.example/f?TOKEN=1&sig=2&Auth=3&key=4&code=5&password=6&secret=7&access_token=8&name=ok",
			"https://x.example/f?TOKEN=REDACTED&sig=REDACTED&Auth=REDACTED&key=REDACTED&code=REDACTED&password=REDACTED&secret=REDACTED&access_token=REDACTED&name=ok"},
		// Percent-encoded parameter name.
		{"https://x.example/f?%74oken=s", "https://x.example/f?%74oken=REDACTED"},
		// Only exact names: "keyword" and "signed" are not secrets.
		{"https://x.example/f?keyword=a&signed=b", "https://x.example/f?keyword=a&signed=b"},
		// Password in userinfo, token in the fragment.
		{"https://u:pw@x.example/a?b=1#access_token=t&x=y", "https://u:REDACTED@x.example/a?b=1#access_token=REDACTED&x=y"},
		// User without password and plain links stay untouched.
		{"https://u@x.example/a", "https://u@x.example/a"},
		{"https://huggingface.co/o/r/resolve/main/model.safetensors", "https://huggingface.co/o/r/resolve/main/model.safetensors"},
		// Not a valid URL: still redacted.
		{"not a url?token=%zz secret", "not a url?token=REDACTED"},
		{"", ""},
	}
	for _, c := range cases {
		if got := RedactURL(c.in); got != c.want {
			t.Errorf("RedactURL(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// TestRedactText: links inside error messages (Go quotes the URL in
// "Get \"<url>\": ...") are redacted, the rest of the text is kept.
func TestRedactText(t *testing.T) {
	cases := []struct{ in, want string }{
		{`failed: Get "https://b.s3.amazonaws.com/f?X-Amz-Signature=abc&a=1": dial tcp: blocked`,
			`failed: Get "https://b.s3.amazonaws.com/f?X-Amz-Signature=REDACTED&a=1": dial tcp: blocked`},
		{"redirect to HTTPS://x.example/a?token=t then http://y.example/b?api_key=k ok",
			"redirect to HTTPS://x.example/a?token=REDACTED then http://y.example/b?api_key=REDACTED ok"},
		{"https://u:pw@x.example/a", "https://u:REDACTED@x.example/a"},
		{"no links here, token=t", "no links here, token=t"},
		{"ends with http", "ends with http"},
		{"", ""},
	}
	for _, c := range cases {
		if got := RedactText(c.in); got != c.want {
			t.Errorf("RedactText(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// TestAuditRedactsURL: Log is the single choke point, so no caller can write
// a signed link's secret to the audit log.
func TestAuditRedactsURL(t *testing.T) {
	a, err := OpenAudit(filepath.Join(t.TempDir(), "audit.log"), 0)
	if err != nil {
		t.Fatal(err)
	}
	signed := "https://b.s3.amazonaws.com/f.bin?X-Amz-Signature=topsecret&X-Amz-Expires=300"
	if err := a.Log(AuditEntry{Identity: "cli:me", Via: "cli", Command: "add", URL: signed, Result: `failed: Get "` + signed + `": blocked`}); err != nil {
		t.Fatal(err)
	}
	got, err := a.Tail(1)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if strings.Contains(got[0].URL, "topsecret") || got[0].URL != "https://b.s3.amazonaws.com/f.bin?X-Amz-Signature=REDACTED&X-Amz-Expires=300" {
		t.Fatalf("audit URL not redacted: %q", got[0].URL)
	}
	if strings.Contains(got[0].Result, "topsecret") || !strings.Contains(got[0].Result, "X-Amz-Signature=REDACTED") {
		t.Fatalf("audit result not redacted: %q", got[0].Result)
	}
}

// TestJournalKeepsFullURL: the journal must keep the real link, or the job
// could not resume.
func TestJournalKeepsFullURL(t *testing.T) {
	j, err := OpenJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	signed := "https://b.s3.amazonaws.com/f.bin?X-Amz-Signature=topsecret"
	if err := j.Save(&Job{ID: "abcd1234", URL: signed}); err != nil {
		t.Fatal(err)
	}
	got, err := j.Load("abcd1234")
	if err != nil || got.URL != signed {
		t.Fatalf("journal URL changed: %v %v", got, err)
	}
}

func TestRedactBotToken(t *testing.T) {
	tok := "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsawZ"
	for _, in := range []string{
		`Post "https://api.telegram.org/bot` + tok + `/getUpdates": dial tcp: i/o timeout`,
		"https://api.telegram.org/bot" + tok + "/sendMessage",
		"token " + tok + " rejected",
	} {
		for name, out := range map[string]string{"RedactText": RedactText(in), "RedactURL": RedactURL(in)} {
			if strings.Contains(out, tok) || strings.Contains(out, "AAHdqTcv") || !strings.Contains(out, Redacted) {
				t.Errorf("%s(%q) = %q", name, in, out)
			}
		}
	}
	// Ordinary text is untouched.
	for _, s := range []string{"job abc12 done at 12:30", "https://example.com/a:b/file.zip", "sha256:" + strings.Repeat("a", 64)} {
		if got := RedactText(s); got != s {
			t.Errorf("RedactText(%q) = %q", s, got)
		}
	}
}
