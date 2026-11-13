package bootstrap

import (
	"io"
	"testing"
)

func TestOfflineUserOptionsAreStandalone(t *testing.T) {
	for _, args := range [][]string{
		{"--users-list"},
		{"--library", "state", "--users-list", "--serve"},
		{"--library", "state", "--users-list", "--user-name", "alice"},
		{"--library", "state", "--user-role", "editor"},
		{"--library", "state", "--user-name", "alice", "--user-role", "owner"},
		{"--library", "state", "--user-name", "alice", "--user-status", "maybe"},
		{"--library", "state", "--user-name", "alice", "--restore-backup", "backup"},
		{"--library", "state", "--user-name", "alice", "--config", "settings.json"},
	} {
		if _, err := Parse(args, io.Discard); err == nil {
			t.Fatalf("accepted conflicting offline options: %v", args)
		}
	}
	options, err := Parse([]string{"--library", "state", "--user-name", "alice", "--user-role", "editor", "--user-password-stdin"}, io.Discard)
	if err != nil || options.UserName != "alice" || !options.UserPasswordStdin {
		t.Fatal(options, err)
	}
}
