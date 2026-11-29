// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package secrets

import (
	"net/url"
	"strings"
)

// RedactURL returns raw without the user and password of its authority, and whether it had any.
// A URL that does not parse is returned as it is, flagged false: the validators refuse such URLs
// on write, so none is stored (spec 034).
func RedactURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw, false
	}
	u.User = nil
	return u.String(), true
}

// HasCredentials reports whether raw carries a user or password in its authority.
func HasCredentials(raw string) bool {
	_, has := RedactURL(raw)
	return has
}

// SameEndpoint reports whether two URLs go to the same endpoint: the same scheme, the same host
// (its case ignored) and the same port, an absent one being the scheme's default (spec 082, US3).
// A stored secret is sent only to the endpoint it was given for: a new host, a new port or a change
// from https to http needs the secret again, while another path or query on the same endpoint keeps
// it. It is the one comparison for every stored secret: checks (saved, tested, and followed through
// a redirect, spec 088), targets and channels. Strict by design, any doubt is "no", which only asks
// for the secret again: a URL that does not parse, is not http or https, has no host, carries
// credentials, or names its host with a trailing dot matches nothing, itself included.
func SameEndpoint(a, b string) bool {
	ea, okA := endpointOf(a)
	eb, okB := endpointOf(b)
	return okA && okB && ea == eb
}

// endpointOf is a URL's scheme, lower-case host and port, or false when SameEndpoint must not trust
// it.
func endpointOf(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", false
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if scheme != "http" && scheme != "https" || host == "" || strings.HasSuffix(host, ".") {
		return "", false
	}
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + host + ":" + port, true
}

// HideQuery returns raw without its user, password, query and fragment, for readers who cannot
// edit it: people put tokens in query strings (spec 082, E5). A URL that does not parse is
// returned empty.
func HideQuery(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}
