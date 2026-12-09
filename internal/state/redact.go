package state

import (
	"net/url"
	"strings"
)

// sensitiveParams are query parameter names (lower case) whose values are
// secrets in signed or tokenised links (S3, CloudFront, GCS, OAuth, ...).
var sensitiveParams = map[string]bool{
	"x-amz-signature": true, "x-amz-credential": true, "x-amz-security-token": true,
	"signature": true, "sig": true, "token": true, "access_token": true, "auth": true,
	"key": true, "policy": true, "key-pair-id": true,
	"x-goog-signature": true, "x-goog-credential": true,
	"code": true, "password": true, "secret": true,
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
