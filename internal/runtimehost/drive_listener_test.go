package runtimehost

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDriveCallbackListenerRejectsUntrustedAddresses(t *testing.T) {
	h, _ := testHost(t)
	for _, callback := range []string{
		"http://remote.example:8080/auth/callback",
		"http://localhost/auth/callback",
		"http://localhost:0/auth/callback",
		"http://user@localhost:8080/auth/callback",
		"http://localhost:8080/not-callback",
		"http://localhost:8080/auth/callback?token=forbidden",
		"http://localhost:8080/auth/callback#fragment",
		"https://remote.example/auth/callback",
		"file:///auth/callback",
	} {
		if err := h.StartDriveCallback(callback, false); err == nil {
			t.Fatalf("accepted unsafe or unreachable callback %q", callback)
		}
	}
}

func TestDriveCallbackDedicatedSocketRespondsAndCloses(t *testing.T) {
	h, _ := testHost(t)
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.StartDriveCallback("http://"+address+"/auth/callback", false); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get("http://" + address + "/auth/callback?state=unknown&code=must-not-reflect-this-code")
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil || response.StatusCode < 400 || strings.Contains(string(body), "must-not-reflect-this-code") {
		t.Fatalf("invalid callback response %d, error %v", response.StatusCode, readErr)
	}
	response, err = client.Get("http://" + address + "/unrelated")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 404 {
		t.Fatal("dedicated callback exposed unrelated paths")
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	connection, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		connection.Close()
		t.Fatal("callback listener survived host shutdown")
	}
	if err := h.StartDriveCallback("http://"+address+"/auth/callback", false); err == nil {
		t.Fatal("callback listener restarted a closed host")
	}
}
