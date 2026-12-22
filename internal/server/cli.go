package server

import (
	"net/url"
	"regexp"
	"strings"
)

// The audit log shows a "CLI equivalent" for every action so it can be
// copied into a terminal. Values that came from a request are quoted, so a
// name or tag containing shell syntax cannot turn into a second command.

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shq returns s as one shell word: unchanged when it only contains safe
// characters, otherwise wrapped in single quotes.
func shq(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// shqJoin quotes each item and joins them with sep (itself shell-safe).
func shqJoin(items []string, sep string) string {
	quoted := make([]string, len(items))
	for i, it := range items {
		quoted[i] = shq(it)
	}
	return strings.Join(quoted, sep)
}

var authIDParts = regexp.MustCompile(`^(hskey-[A-Za-z]+-)(.+)$`)

// shortAuthID keeps enough of a registration auth ID to recognise it in the
// history but not enough to use it: the ID is what authorises registering a
// device, and a failed attempt can leave it valid. The "hskey-<kind>-" label
// is kept, followed by the first few characters of the secret part.
func shortAuthID(id string) string {
	label, secret := "", id
	if m := authIDParts.FindStringSubmatch(id); m != nil {
		label, secret = m[1], m[2]
	}
	keep := 6
	if len(secret) < 2*keep {
		keep = len(secret) / 2
	}
	return label + secret[:keep] + "…"
}

// scrubAuthID replaces every occurrence of a registration auth ID in text by
// its shortened form. Error texts go through it before they are stored or
// answered: a failed connection names the whole request URL, and headscale
// may quote the ID back.
func scrubAuthID(text, authID string) string {
	if authID == "" {
		return text
	}
	short := shortAuthID(authID)
	text = strings.ReplaceAll(text, authID, short)
	// The ID is also there as a URL writes it.
	if esc := url.PathEscape(authID); esc != authID {
		text = strings.ReplaceAll(text, esc, short)
	}
	return text
}
