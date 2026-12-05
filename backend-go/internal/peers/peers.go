// Package peers normalises Telegram peer references.
package peers

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// ErrEmpty is returned for a blank reference.
var ErrEmpty = errors.New("peer reference is empty")

var (
	usernameRe = regexp.MustCompile(`^@?([A-Za-z][A-Za-z0-9_]{3,31})$`)
	inviteRe   = regexp.MustCompile(`(?i)^(?:https?://)?t(?:elegram)?\.me/(?:\+|joinchat/)([A-Za-z0-9_-]{8,})/?$`)
	linkRe     = regexp.MustCompile(`(?i)^(?:https?://)?t(?:elegram)?\.me/(?:s/)?([A-Za-z][A-Za-z0-9_]{3,31})/?$`)
)

// Ref is a parsed peer reference.
type Ref struct {
	Raw      string
	Username string
	Invite   string
	NumericID int64
}

// IsInvite reports whether the reference is an invite hash.
func (r Ref) IsInvite() bool { return r.Invite != "" }

// Parse accepts @username, plain username, t.me links, invite links and
// numeric chat ids.
func Parse(raw string) (Ref, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return Ref{}, ErrEmpty
	}
	if m := inviteRe.FindStringSubmatch(value); m != nil {
		return Ref{Raw: value, Invite: m[1]}, nil
	}
	if m := linkRe.FindStringSubmatch(value); m != nil {
		return Ref{Raw: value, Username: m[1]}, nil
	}
	if m := usernameRe.FindStringSubmatch(value); m != nil {
		return Ref{Raw: value, Username: m[1]}, nil
	}
	if id, err := strconv.ParseInt(strings.TrimPrefix(value, "-"), 10, 64); err == nil {
		if strings.HasPrefix(value, "-") {
			id = -id
		}
		return Ref{Raw: value, NumericID: id}, nil
	}
	return Ref{}, errors.New("cannot parse peer reference: " + value)
}
