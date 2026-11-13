package bootstrap

import (
	"io"
	"testing"
)

func TestOfflineAccessOptionsAreStandaloneAndBounded(t *testing.T) {
	for _, args := range [][]string{
		{"--access-list"},
		{"--library=state", "--access-list", "--server"},
		{"--library=state", "--access-list", "--users-list"},
		{"--library=state", "--access-list", "--config=saved.json"},
		{"--library=state", "--access-list", "--access-token-revoke=id"},
		{"--library=state", "--access-token-issue=owner"},
		{"--library=state", "--access-token-rotate=id"},
		{"--library=state", "--access-list", "--access-revision=1"},
		{"--library=state", "--access-token-revoke=id", "--access-label=unexpected"},
		{"--library=state", "--remote-session-max-age=30m", "--access-revision=1"},
		{"--library=state", "--remote-session-max-age=2161h", "--access-revision=1"},
		{"--library=state", "--remote-session-max-age=1h0.5s", "--access-revision=1"},
		{"--library=state", "--access-role=viewer"},
	} {
		if _, err := Parse(args, io.Discard); err == nil {
			t.Fatalf("accepted conflicting access options: %v", args)
		}
	}
	for _, action := range [][]string{
		{"--access-list"},
		{"--access-token-issue=owner", "--access-role=viewer", "--access-scope=enroll", "--access-label=Tablet", "--access-lifetime=24h"},
		{"--access-token-rotate=id", "--access-revision=1"},
		{"--access-token-revoke=id"},
		{"--access-device-revoke=id"},
		{"--remote-session-max-age=1h", "--access-revision=1"},
		{"--remote-session-max-age=2160h", "--access-revision=1"},
	} {
		if _, err := Parse(append([]string{"--library=state"}, action...), io.Discard); err != nil {
			t.Fatalf("valid access action %v: %v", action, err)
		}
	}
}
