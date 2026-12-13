//go:build integration

package native_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestSameExecutableHeadlessEnrollmentDurableSessionAndRevocation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	issue := exec.Command(os.Getenv("PICLIB_TEST_BINARY"), "--library="+root, "--access-token-issue=owner",
		"--access-role=viewer", "--access-scope=enroll", "--access-label=Synthetic process browser", "--access-lifetime=72h")
	data, err := issue.Output()
	if err != nil {
		t.Fatal("offline enrollment token issuance failed", err)
	}
	var issued runtimehost.TokenIssuedDTO
	if err := json.Unmarshal(data, &issued); err != nil || len(issued.Token) != 48 {
		t.Fatal("invalid show-once token output", err)
	}
	process := testutil.StartRuntime(t, "--server", "--library="+root)
	process.Library = root
	access := process.Access(t)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &testutil.RuntimeClient{URL: access.URL, HTTP: &http.Client{Jar: jar, Timeout: 5 * time.Second}}
	body, _ := json.Marshal(runtimehost.TokenExchangeCommand{Token: issued.Token, Label: "Synthetic persistent process device"})
	browser.Request(t, "POST", "/api/v1/enrollment/token", string(body), 200).Body.Close()
	response := browser.Request(t, "GET", "/api/v1/session", "", 200)
	if err := json.NewDecoder(response.Body).Decode(&browser.Session); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	original := browser.Session
	browser.Request(t, "GET", "/api/v1/library", "", 200).Body.Close()
	browser.Request(t, "POST", "/api/v1/albums", `{}`, 403).Body.Close()
	browser.Request(t, "POST", "/api/v1/enrollment/start", `{"label":"No GUI"}`, 503).Body.Close()
	process.Signal(t, os.Interrupt)
	process.Wait(t)
	address := strings.TrimPrefix(access.URL, "http://")
	next := testutil.StartRuntime(t, "--server", "--library="+root, "--listen="+address)
	next.Library = root
	next.Access(t)
	response = browser.Request(t, "GET", "/api/v1/session", "", 200)
	var retained runtimehost.Session
	if err := json.NewDecoder(response.Body).Decode(&retained); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if retained != original {
		t.Fatal("process restart slid expiry or changed durable browser session")
	}
	owner := testutil.PairRuntime(t, next.Access(t))
	body, _ = json.Marshal(runtimehost.AccessRevokeCommand{ID: issued.Credential.ID})
	owner.Request(t, "POST", "/api/v1/access/tokens/revoke", string(body), 200).Body.Close()
	browser.Request(t, "GET", "/api/v1/library", "", 401).Body.Close()
	next.Signal(t, os.Interrupt)
	next.Wait(t)
	if strings.Contains(process.Output()+next.Output(), issued.Token) || strings.Contains(process.Output()+next.Output(), runtimehost.AccessVerifier(issued.Token)) {
		t.Fatal("credential material leaked into process output")
	}
}
