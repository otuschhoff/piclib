package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
)

// The existing native smoke harness emulates the browser user's number choice
// in Go; only the real trusted WebKit UI can approve the request.
func enrollmentBrowserCheck(ctx context.Context, origin string, requests <-chan runtimehost.DesktopConnectionDTO) error {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	call := func(path string, input, output any) error {
		var data []byte
		var err error
		method := "GET"
		if input != nil {
			method = "POST"
			data, err = json.Marshal(input)
			if err != nil {
				return err
			}
		}
		request, err := http.NewRequestWithContext(ctx, method, origin+"/api/v1/"+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		request.Header.Set("Origin", origin)
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return fmt.Errorf("browser acceptance %s returned HTTP %d", path, response.StatusCode)
		}
		if output != nil {
			return json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(output)
		}
		return nil
	}
	var challenge runtimehost.ConnectionDTO
	if err := call("enrollment/start", runtimehost.ConnectionStartCommand{Label: "Phase 20 native acceptance browser"}, &challenge); err != nil {
		return err
	}
	var trusted runtimehost.DesktopConnectionDTO
	select {
	case trusted = <-requests:
	case <-ctx.Done():
		return ctx.Err()
	}
	if trusted.ID != challenge.ID || len(challenge.Choices) != 3 {
		return fmt.Errorf("native and browser enrollment request identities differ")
	}
	if err := call("enrollment/answer", runtimehost.ConnectionAnswerCommand{ID: challenge.ID, Number: trusted.CorrectNumber}, nil); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status runtimehost.ConnectionDTO
		if err := call("enrollment/status", runtimehost.ConnectionCommand{ID: challenge.ID}, &status); err != nil {
			return err
		}
		if status.Status == "ready" {
			break
		}
		if status.Status != "pending" && status.Status != "approved" {
			return fmt.Errorf("native enrollment request terminated without approval")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	if err := call("enrollment/complete", runtimehost.ConnectionCommand{ID: challenge.ID}, nil); err != nil {
		return err
	}
	var capabilities runtimehost.Capabilities
	if err := call("capabilities", nil, &capabilities); err != nil {
		return err
	}
	if capabilities.AccessRole != "viewer" || capabilities.PrincipalID != "1" || capabilities.CanEdit || capabilities.CanManageUsers {
		return fmt.Errorf("native enrollment approval did not preserve the viewer ceiling")
	}
	return nil
}
