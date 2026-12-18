// Package validate checks user-supplied identifiers before they reach LDAP,
// sendmail or the filesystem (home directories are derived from the uid).
package validate

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
)

var (
	// POSIX-safe login name: starts with a letter, max 32 chars.
	uidRe = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,31}$`)
	// Group names follow the same rules as login names, allowing a leading digit.
	groupRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// UID validates a login name.
func UID(uid string) error {
	if !uidRe.MatchString(uid) {
		return fmt.Errorf("invalid uid %q: use lowercase letters, digits, '.', '_' or '-', starting with a letter (max 32 chars)", uid)
	}
	return nil
}

// Ref validates an identifier used to look up or reference an existing entry
// (path parameters, membership lists). DNs and filters are escaped, so this only
// rejects values that can never be valid, letting admins manage legacy entries
// whose names predate the stricter creation rules (UID / GroupName).
func Ref(kind, v string) error {
	if v == "" || len(v) > 256 {
		return fmt.Errorf("invalid %s", kind)
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return fmt.Errorf("invalid %s", kind)
		}
	}
	return nil
}

// GroupName validates a group name.
func GroupName(name string) error {
	if !groupRe.MatchString(name) {
		return fmt.Errorf("invalid group name %q: use lowercase letters, digits, '.', '_' or '-' (max 64 chars)", name)
	}
	return nil
}

// Email validates a bare email address (no display name, no header-injection characters).
func Email(email string) error {
	if strings.ContainsAny(email, "\r\n") {
		return fmt.Errorf("invalid email address")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return fmt.Errorf("invalid email address %q", email)
	}
	return nil
}

// PersonName validates a first or last name.
func PersonName(field, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len([]rune(name)) > 64 {
		return fmt.Errorf("%s is too long (max 64 characters)", field)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s contains invalid characters", field)
		}
	}
	return nil
}

// Password enforces a minimum length for explicitly supplied passwords.
func Password(pw string) error {
	if len(pw) < 10 {
		return fmt.Errorf("password must be at least 10 characters")
	}
	return nil
}

// DefaultUID derives a login name from first and last name: first letter of
// the first name + last name, lowercased, with anything not uid-safe removed.
func DefaultUID(first, last string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(firstRune(first) + last) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func firstRune(s string) string {
	for _, r := range strings.TrimSpace(s) {
		return string(r)
	}
	return ""
}
