package engine

import (
	"compress/gzip"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/lintlabbuild/lint-rdl/internal/policy"
)

// A server that won't hand out a file often answers with a web page
// instead, sometimes with status 200. Its title is the best explanation
// there is ("Google Drive - Quota exceeded"), so rdl reports it. A title
// that says the refusal is temporary makes the download retry later.

const (
	pageReadMax  = 64 << 10
	pageTitleMax = 100
	pageTimeout  = 10 * time.Second
	// pageRetryWait is how long to wait after a temporary refusal page.
	// These limits usually last hours, so asking sooner is no use.
	pageRetryWait = time.Hour
)

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// temporaryTitles are phrases, not site names, so they work on any site.
var temporaryTitles = []string{
	"quota exceeded", "download limit", "bandwidth limit", "rate limit",
	"too many requests", "temporarily unavailable",
}

// isPage reports whether resp is a web page although a file named name
// (or the name the response itself gives) was expected.
func isPage(resp *http.Response, name string) bool {
	if n := filenameFromDisposition(resp.Header.Get("Content-Disposition")); n != "" {
		name = policy.SanitizeFilename(n, name)
	}
	return isHTMLType(resp.Header.Get("Content-Type")) && !wantsHTML(name)
}

// pageErr reads the start of a refusal page and returns the download error.
// It consumes resp.Body.
func pageErr(resp *http.Response) error {
	title := pageTitle(resp)
	msg := "server sent a web page (text/html) instead of the file"
	if title == "" {
		return permErr("%s; it may be a login or error page", msg)
	}
	msg = fmt.Sprintf("%s, titled %q", msg, title)
	low := strings.ToLower(title)
	for _, p := range temporaryTitles {
		if strings.Contains(low, p) {
			e := retryErr("%s; this kind of limit usually clears by itself", msg).(*attemptError)
			e.wait = pageRetryWait
			return e
		}
	}
	return permErr("%s; it may be a login or error page", msg)
}

// pageTitle returns the page's <title> as one short printable line, or "".
// The text comes from the server and is shown to people and agents.
func pageTitle(resp *http.Response) string {
	t := time.AfterFunc(pageTimeout, func() { resp.Body.Close() })
	defer t.Stop()
	var body io.Reader = resp.Body
	switch strings.ToLower(resp.Header.Get("Content-Encoding")) {
	case "gzip", "x-gzip":
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			return ""
		}
		defer gz.Close()
		body = gz
	}
	b, _ := io.ReadAll(io.LimitReader(body, pageReadMax))
	m := titleRe.FindSubmatch(b)
	if m == nil {
		return ""
	}
	s := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(html.UnescapeString(string(m[1])), ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > pageTitleMax {
		s = string(r[:pageTitleMax]) + "..."
	}
	return s
}
