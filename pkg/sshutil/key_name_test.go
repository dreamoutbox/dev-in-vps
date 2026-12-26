package sshutil

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func generateTestAuthorizedKey(t *testing.T, comment string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate ed25519 key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("failed to convert to ssh public key: %v", err)
	}
	keyLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	if comment == "" {
		return keyLine
	}
	return keyLine + " " + comment
}

func TestDefaultKeyName(t *testing.T) {
	origUsername := currentUsername
	origHostname := currentHostname
	t.Cleanup(func() {
		currentUsername = origUsername
		currentHostname = origHostname
	})

	currentUsername = func() string { return "fallback-user" }
	currentHostname = func() string { return "fallback-host" }

	fixedTime := time.Date(2026, time.December, 26, 15, 10, 42, 0, time.UTC)

	tests := []struct {
		name       string
		pubContent string
		want       string
	}{
		{
			name:       "parses user and host from comment",
			pubContent: generateTestAuthorizedKey(t, "alice@workstation"),
			want:       "dev-vps-pub-key-alice-workstation-26-12-2026-15-10-42",
		},
		{
			name:       "falls back when comment is missing",
			pubContent: generateTestAuthorizedKey(t, ""),
			want:       "dev-vps-pub-key-fallback-user-fallback-host-26-12-2026-15-10-42",
		},
		{
			name:       "falls back when comment has no at sign",
			pubContent: generateTestAuthorizedKey(t, "no-at"),
			want:       "dev-vps-pub-key-fallback-user-fallback-host-26-12-2026-15-10-42",
		},
		{
			name:       "falls back for missing host part",
			pubContent: generateTestAuthorizedKey(t, "alice@"),
			want:       "dev-vps-pub-key-alice-fallback-host-26-12-2026-15-10-42",
		},
		{
			name:       "falls back for missing user part",
			pubContent: generateTestAuthorizedKey(t, "@devbox"),
			want:       "dev-vps-pub-key-fallback-user-devbox-26-12-2026-15-10-42",
		},
		{
			name:       "sanitizes whitespace and special characters",
			pubContent: generateTestAuthorizedKey(t, "alice smith!!@my   box/prod--1"),
			want:       "dev-vps-pub-key-alice-smith-my-box-prod-1-26-12-2026-15-10-42",
		},
		{
			name:       "keeps allowed punctuation dot underscore dash",
			pubContent: generateTestAuthorizedKey(t, "dev.user_1@mac-mini.local"),
			want:       "dev-vps-pub-key-dev.user_1-mac-mini.local-26-12-2026-15-10-42",
		},
		{
			name:       "falls back when parsed key is invalid",
			pubContent: "not-a-valid-ssh-key",
			want:       "dev-vps-pub-key-fallback-user-fallback-host-26-12-2026-15-10-42",
		},
		{
			name:       "falls back to literal defaults if sanitized parts are empty",
			pubContent: generateTestAuthorizedKey(t, "!!!@###"),
			want:       "dev-vps-pub-key-user-host-26-12-2026-15-10-42",
		},
		{
			name:       "zero-pads dd-mm-yyyy-HH-MM-SS timestamp",
			pubContent: generateTestAuthorizedKey(t, "z@mypc") + "\n",
			want:       "dev-vps-pub-key-z-mypc-26-12-2026-15-10-42",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DefaultKeyName(tc.pubContent, fixedTime)
			if got != tc.want {
				t.Errorf("DefaultKeyName() = %q, want %q", got, tc.want)
			}
		})
	}

	earlyTime := time.Date(2026, time.January, 5, 4, 3, 2, 0, time.UTC)
	got := DefaultKeyName(generateTestAuthorizedKey(t, "z@mypc"), earlyTime)
	want := "dev-vps-pub-key-z-mypc-05-01-2026-04-03-02"
	if got != want {
		t.Errorf("DefaultKeyName(earlyTime) = %q, want %q", got, want)
	}
}
