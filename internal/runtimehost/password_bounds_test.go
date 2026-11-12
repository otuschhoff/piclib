package runtimehost

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPasswordChangeSupportsFullUTF8ByteLimitWithJSONEscaping(t *testing.T) {
	h, _, desktop := productionHost(t)
	current, next := strings.Repeat(`"`, 1024), strings.Repeat(`\`, 1024)
	setup, err := json.Marshal(PasswordSetup{current})
	if err != nil {
		t.Fatal(err)
	}
	desktop.call("POST", "/api/v1/account/setup", string(setup), 200).Body.Close()
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	passwordLogin(t, browser, current)
	command, err := json.Marshal(PasswordChange{CurrentPassword: current, NewPassword: next})
	if err != nil {
		t.Fatal(err)
	}
	if len(command) <= 4096 || len(command) > 8192 {
		t.Fatalf("test does not exercise escaped two-password bound: %d", len(command))
	}
	browser.call("POST", "/api/v1/account/password", string(command), 200).Body.Close()
	passwordLogin(t, browser, next)
	browser.call("POST", "/api/v1/account/password", string(command)+strings.Repeat(" ", 8193-len(command)), 400).Body.Close()
}
