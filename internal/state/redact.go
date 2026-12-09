package state

import (
	"net/url"
	"regexp"
	"strings"
)

// botTokenRe matches a Telegram bot token (`<bot id>:<secret>`), which the
// Bot API puts in the URL path (`/bot<token>/getUpdates`), so it shows up
// in Go's network error messages.
var botTokenRe = regexp.MustCompile(`[0-9]{5,}:[A-Za-z0-9_-]{30,}`)

// RedactBotTokens replaces Telegram bot tokens in s.
func RedactBotTokens(s string) string {
	if !strings.Contains(s, ":") {
		return s
	}
	return botTokenRe.ReplaceAllString(s, Redacted)
}

// sensitiveParams are query parameter names (lower case) whose values are
// secrets in signed or tokenised links (S3, CloudFront, GCS, OAuth, ...).
var sensitiveParams = map[string]bool{
	"x-amz-signature": true, "x-amz-credential": true, "x-amz-security-token": true,
	"signature": true, "sig": true, "token": true, "access_token": true, "auth": true,
	"key": true, "policy": true, "key-pair-id": true,
	"x-goog-signature": true, "x-goog-credential": true,
	"code": true, "password": true, "secret": true,
	"api_key": true, "apikey": true, "client_secret": true, "refresh_token": true,
	"id_token": true, "private_token": true,
}

// Redacted replaces secret values.
const Redacted = "REDACTED"

// RedactURL hides secrets in a link before it is logged: the values of
// sensitive query (and fragment) parameters, matched case-insensitively,
// and the password in user:password@. Everything else is kept as is, so
// the log still shows which file was fetched. It works on text that is not
// a valid URL too.
func RedactURL(raw string) string {
	if raw == "" {
		return raw
	}
	raw = RedactBotTokens(raw)
	rest, frag, hasFrag := strings.Cut(raw, "#")
	base, query, hasQuery := strings.Cut(rest, "?")
	base = redactUserinfo(base)
	out := base
	if hasQuery {
		out += "?" + redactParams(query)
	}
	if hasFrag {
		out += "#" + redactParams(frag)
	}
	return out
}

func redactParams(s string) string {
	parts := strings.Split(s, "&")
	for i, p := range parts {
		name, _, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		n, err := url.QueryUnescape(name)
		if err != nil {
			n = name
		}
		if sensitiveParams[strings.ToLower(strings.TrimSpace(n))] {
			parts[i] = name + "=" + Redacted
		}
	}
	return strings.Join(parts, "&")
}

// redactUserinfo replaces the password in scheme://user:password@host.
func redactUserinfo(base string) string {
	scheme, after, ok := strings.Cut(base, "://")
	if !ok {
		return base
	}
	authority, path, hasPath := strings.Cut(after, "/")
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return base
	}
	user, _, hasPw := strings.Cut(authority[:at], ":")
	if !hasPw {
		return base
	}
	out := scheme + "://" + user + ":" + Redacted + authority[at:]
	if hasPath {
		out += "/" + path
	}
	return out
}

// RedactText applies RedactURL to every http(s) link inside free text, such
// as an error message ("Get \"https://...?X-Amz-Signature=...\": ..."). A link
// ends at white space, a quote or an angle bracket. Telegram bot tokens are
// removed anywhere in the text.
func RedactText(s string) string {
	s = RedactBotTokens(s)
	var b strings.Builder
	for {
		i := indexLink(s)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]
		end := strings.IndexAny(s, " \t\r\n\"'`<>")
		if end < 0 {
			end = len(s)
		}
		b.WriteString(RedactURL(s[:end]))
		s = s[end:]
	}
}

// indexLink returns the start of the first "http://" or "https://" in s
// (any letter case), or -1.
func indexLink(s string) int {
	for i := 0; i+7 <= len(s); i++ {
		if s[i] != 'h' && s[i] != 'H' {
			continue
		}
		rest := strings.ToLower(s[i:min(i+8, len(s))])
		if strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") {
			return i
		}
	}
	return -1
}
