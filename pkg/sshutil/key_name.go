package sshutil

import (
	"fmt"
	"os"
	"os/user"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	// DefaultKeyNamePrefix prefixes generated SSH key names registered on cloud providers.
	DefaultKeyNamePrefix = "dev-vps-pub-key"

	// keyNameTimestampLayout formats timestamps as dd-mm-yyyy-HH-MM-SS in local time.
	keyNameTimestampLayout = "02-01-2006-15-04-05"

	defaultUsernameFallback = "user"
	defaultHostnameFallback = "host"
)

var (
	// currentUsername resolves the local OS username, falling back to "user".
	// Replaced in tests for deterministic output.
	currentUsername = func() string {
		currentUser, err := user.Current()
		if err != nil || strings.TrimSpace(currentUser.Username) == "" {
			return defaultUsernameFallback
		}
		return currentUser.Username
	}

	// currentHostname resolves the local machine hostname, falling back to "host".
	// Replaced in tests for deterministic output.
	currentHostname = func() string {
		hostname, err := os.Hostname()
		if err != nil || strings.TrimSpace(hostname) == "" {
			return defaultHostnameFallback
		}
		return hostname
	}
)

// DefaultKeyName generates a provider SSH key name using the format
// dev-vps-pub-key-<user>-<machine>-<dd-mm-yyyy-HH-MM-SS>.
// It prefers user and machine extracted from the public key comment ("user@machine")
// and falls back to the current OS username and hostname when missing or malformed.
//
// Input args:
//   - pubContent: authorized_keys formatted SSH public key string.
//   - now: timestamp used to format the dd-mm-yyyy-HH-MM-SS suffix.
//
// Returns:
//   - string: sanitized SSH key name ready for provider registration.
//
// Example:
//
//	name := sshutil.DefaultKeyName(pubKey, time.Now())
func DefaultKeyName(pubContent string, now time.Time) string {
	var rawUser, rawHost string

	if _, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(pubContent))); err == nil {
		if userPart, hostPart, hasAt := strings.Cut(strings.TrimSpace(comment), "@"); hasAt {
			rawUser = userPart
			rawHost = hostPart
		}
	}

	if strings.TrimSpace(rawUser) == "" {
		rawUser = currentUsername()
	}
	if strings.TrimSpace(rawHost) == "" {
		rawHost = currentHostname()
	}

	userPart := sanitizeKeyNamePart(rawUser, defaultUsernameFallback)
	hostPart := sanitizeKeyNamePart(rawHost, defaultHostnameFallback)

	return fmt.Sprintf("%s-%s-%s-%s", DefaultKeyNamePrefix, userPart, hostPart, now.Format(keyNameTimestampLayout))
}

// sanitizeKeyNamePart replaces characters outside [A-Za-z0-9._-] with '-',
// collapses consecutive dashes, trims leading/trailing dashes, and applies fallback if empty.
func sanitizeKeyNamePart(raw string, fallback string) string {
	var builder strings.Builder
	prevDash := false

	for _, r := range strings.TrimSpace(raw) {
		if r != '-' && isAllowedKeyNameRune(r) {
			builder.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash {
			builder.WriteByte('-')
			prevDash = true
		}
	}

	cleaned := strings.Trim(builder.String(), "-")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

// isAllowedKeyNameRune reports whether r is permitted verbatim in a key name segment.
func isAllowedKeyNameRune(r rune) bool {
	if r >= 'A' && r <= 'Z' {
		return true
	}
	if r >= 'a' && r <= 'z' {
		return true
	}
	if r >= '0' && r <= '9' {
		return true
	}
	return r == '.' || r == '_' || r == '-'
}
