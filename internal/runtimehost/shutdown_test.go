package runtimehost

import (
	"io"
	"net/http"
	"net/http/httptrace"
	"testing"
	"time"
)

func TestLogoutGracefullyEndsEventsAfterWriteDeadline(t *testing.T) {
	h, _, _ := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := browserClient(t, h)
	browser.client.Timeout = 10 * time.Second
	end := eventEnd(t, browser)
	timer := time.NewTimer(5200 * time.Millisecond)
	defer timer.Stop()
	<-timer.C
	browser.call("POST", "/api/v1/session/logout", `{}`, 200).Body.Close()
	awaitEventEnd(t, end)
}

func TestQuitDoesNotWaitOnItsOwnNativeConfigurationLock(t *testing.T) {
	h, _, desktop := productionHost(t)
	reader, writer := io.Pipe()
	defer writer.Close()
	request, err := http.NewRequest("POST", desktop.base+"/api/v1/desktop/browser/configure", reader)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", desktop.base)
	request.Header.Set("X-Piclib-CSRF", desktop.session.CSRF)
	request.Header.Set("Expect", "100-continue")
	reading := make(chan struct{})
	request = request.WithContext(httptrace.WithClientTrace(request.Context(), &httptrace.ClientTrace{
		Got100Continue: func() { close(reading) },
	}))
	response := make(chan error, 1)
	go func() {
		result, err := desktop.client.Do(request)
		if err == nil {
			_, err = io.Copy(io.Discard, result.Body)
			result.Body.Close()
		}
		response <- err
	}()
	select {
	case <-reading:
	case <-time.After(2 * time.Second):
		t.Fatal("native configuration handler did not begin reading")
	}
	stopping := make(chan struct{})
	h.desktop.server.RegisterOnShutdown(func() { close(stopping) })
	closed := make(chan error, 1)
	go func() { closed <- h.Close() }()
	select {
	case <-stopping:
	case <-time.After(2 * time.Second):
		t.Fatal("desktop shutdown did not begin")
	}
	if _, err := io.WriteString(writer, `{"listen":"127.0.0.1:0"}`); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-response:
		if err != nil {
			t.Fatalf("native configuration command failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("native configuration command remained blocked by Quit")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Quit exceeded the incomplete-header grace period")
	}
}
