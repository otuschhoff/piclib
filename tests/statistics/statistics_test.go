//go:build statisticsbrowser

package statistics_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

type browserAccount struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func TestRealBrowserSharedSettings(t *testing.T) {
	testRealBrowser(t, "settings")
}

func TestRealBrowserShellNavigation(t *testing.T) {
	testRealBrowser(t, "navigation")
}

func TestRealBrowserPhotoViewer(t *testing.T) {
	testRealBrowser(t, "viewer")
}

func TestRealBrowserPhotoVariants(t *testing.T) {
	testRealBrowser(t, "variants")
}

func TestRealBrowserPhotoPrivacy(t *testing.T) {
	testRealBrowser(t, "privacy")
}

func TestRealBrowserGuidedIntake(t *testing.T) {
	testRealBrowser(t, "intake")
}

func TestRealBrowserTaskReview(t *testing.T) {
	testRealBrowser(t, "review")
}

func TestRealBrowserRevokedAccess(t *testing.T) {
	testRealBrowser(t, "access")
}

func TestRealBrowserEventRefresh(t *testing.T) {
	testRealBrowser(t, "events")
}

func TestRealBrowserUnifiedFilters(t *testing.T) {
	testRealBrowser(t, "filters")
}

func TestRealBrowserTagFilters(t *testing.T) {
	testRealBrowser(t, "tags")
}

func testRealBrowser(t *testing.T, scenario string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "photos")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	type observed struct {
		hash     [32]byte
		modified time.Time
	}
	originals := map[string]observed{}
	var expectedBytes int64
	for index, name := range []string{"one.jpg", "two.jpg", "three.jpg"} {
		path := filepath.Join(source, name)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		encodeErr := jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 64+index, 48+index)), nil)
		if err := errors.Join(encodeErr, file.Close()); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		originals[path] = observed{sha256.Sum256(data), info.ModTime()}
		expectedBytes += info.Size()
	}
	navigationSource := filepath.Join(t.TempDir(), "navigation-photos")
	if err := os.Mkdir(navigationSource, 0700); err != nil {
		t.Fatal(err)
	}
	sample, err := os.ReadFile(filepath.Join(source, "one.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	for index := range 240 {
		path := filepath.Join(navigationSource, fmt.Sprintf("nav-%03d.jpg", index))
		if err := os.WriteFile(path, sample, 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		originals[path] = observed{sha256.Sum256(sample), info.ModTime()}
	}
	navigationFiles := 240
	if scenario == "variants" || scenario == "privacy" {
		raw, err := os.ReadFile(testutil.NativeFixture(t, "olympus-em5.orf"))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(navigationSource, "one.ORF")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		originals[path] = observed{sha256.Sum256(raw), info.ModTime()}
		navigationFiles++
	}
	args := []string{"--server", "--authorize-root=" + source, "--authorize-root=" + navigationSource}
	if scenario == "intake" {
		destination := filepath.Join(t.TempDir(), "guided-managed")
		if err := os.Mkdir(destination, 0700); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--authorize-root="+destination)
	}
	var server *testutil.RuntimeProcess
	if scenario == "events" {
		server = testutil.StartRuntimeFor(t, 120*time.Second, args...)
	} else {
		server = testutil.StartRuntime(t, args...)
	}
	client := testutil.PairRuntime(t, server.Access(t))
	ownerPassword, viewerPassword, editorPassword := "Owned-phase23-"+rand.Text(), "Viewer-phase23-"+rand.Text(), "Editor-shell-"+rand.Text()
	body, err := json.Marshal(runtimehost.PasswordSetup{Password: ownerPassword})
	if err != nil {
		t.Fatal(err)
	}
	response := client.Request(t, "POST", "/api/v1/account/setup", string(body), 200)
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	client = testutil.PairRuntime(t, server.Access(t))
	body, err = json.Marshal(runtimehost.PrincipalCommand{Username: "statistics-viewer", Role: "viewer", Password: viewerPassword})
	if err != nil {
		t.Fatal(err)
	}
	response = client.Request(t, "POST", "/api/v1/users", string(body), 200)
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(runtimehost.PrincipalCommand{Username: "navigation-editor", Role: "editor", Password: editorPassword})
	if err != nil {
		t.Fatal(err)
	}
	response = client.Request(t, "POST", "/api/v1/users", string(body), 200)
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	response = client.Request(t, "GET", "/api/v1/roots", "", 200)
	var roots runtimehost.RootList
	if err := json.NewDecoder(response.Body).Decode(&roots); err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	expectedRoots := 2
	if scenario == "intake" {
		expectedRoots++
	}
	if len(roots.Roots) != expectedRoots {
		t.Fatal("owned browser source was not registered")
	}
	var initialRoot, navigationRoot, managedRoot string
	for _, root := range roots.Roots {
		switch root.Name {
		case "photos":
			initialRoot = root.ID
		case "navigation-photos":
			navigationRoot = root.ID
		case "guided-managed":
			managedRoot = root.ID
		}
	}
	if initialRoot == "" || navigationRoot == "" {
		t.Fatal("browser fixture root identities missing")
	}
	if scenario != "intake" {
		body, err = json.Marshal(runtimehost.ScanCommand{RootID: initialRoot, RequestKey: "phase23-browser-owned"})
		if err != nil {
			t.Fatal(err)
		}
		response = client.Request(t, "POST", "/api/v1/scans/start", string(body), 200)
		var job runtimehost.JobDTO
		if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
			t.Fatal(err)
		}
		if err := response.Body.Close(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(15 * time.Second)
		scanned := false
		for !scanned {
			response = client.Request(t, "GET", "/api/v1/scans", "", 200)
			var runs runtimehost.ScanList
			if err := json.NewDecoder(response.Body).Decode(&runs); err != nil {
				t.Fatal(err)
			}
			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
			for _, run := range runs.Scans {
				if run.ID != job.ID {
					continue
				}
				if run.State == "failed" || run.State == "completed_with_errors" {
					t.Fatal("owned browser fixture scan failed")
				}
				if run.State == "completed" {
					if run.Cataloged != 3 {
						t.Fatal("owned browser fixture scan omitted a photo")
					}
					scanned = true
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("owned browser fixture scan did not finish")
			}
			if !scanned {
				time.Sleep(20 * time.Millisecond)
			}
		}
		data := testutil.RebuildStatistics(t, client)
		verified := false
		for _, row := range data.Categories {
			if row.ID == "tracked" {
				if row.Photos != "3" || row.Files != "3" || row.Bytes != strconv.FormatInt(expectedBytes, 10) {
					t.Fatal("accounting did not match the independent physical fixture inventory")
				}
				verified = true
			}
		}
		if !verified {
			t.Fatal("tracked statistics category was omitted")
		}
	}
	fixture := struct {
		ControlToken       string           `json:"controlToken,omitempty"`
		ThumbnailControl   string           `json:"thumbnailControl,omitempty"`
		EventControl       string           `json:"eventControl,omitempty"`
		URL                string           `json:"url"`
		Accounts           []browserAccount `json:"accounts"`
		NavigationAccounts []browserAccount `json:"navigationAccounts"`
		NavigationRoot     string           `json:"navigationRoot"`
		Scenario           string           `json:"scenario"`
		InitialRoot        string           `json:"initialRoot"`
		ManagedRoot        string           `json:"managedRoot"`
		SourceFile         string           `json:"sourceFile"`
		Expected           struct {
			Files  string `json:"files"`
			Photos string `json:"photos"`
			Bytes  string `json:"bytes"`
		} `json:"expected"`
	}{URL: client.URL, Accounts: []browserAccount{{"owner", ownerPassword, "owner"}, {"statistics-viewer", viewerPassword, "viewer"}},
		NavigationRoot: navigationRoot, Scenario: scenario, InitialRoot: initialRoot, ManagedRoot: managedRoot, SourceFile: filepath.Join(source, "one.jpg"), NavigationAccounts: []browserAccount{{"owner", ownerPassword, "owner"}, {"navigation-editor", editorPassword, "editor"}, {"statistics-viewer", viewerPassword, "viewer"}}}
	fixture.Expected.Files, fixture.Expected.Photos, fixture.Expected.Bytes = "3", "3", strconv.FormatInt(expectedBytes, 10)
	if scenario == "congestion" {
		fixture.URL, fixture.ThumbnailControl = thumbnailCongestionProxy(t, client.URL)
	}
	if scenario == "events" {
		fixture.URL, fixture.EventControl = eventReconnectProxy(t, client.URL)
	}
	if scenario == "access" {
		response = client.Request(t, "GET", "/api/v1/users", "", 200)
		var users runtimehost.PrincipalList
		decodeErr := json.NewDecoder(response.Body).Decode(&users)
		if err := errors.Join(decodeErr, response.Body.Close()); err != nil {
			t.Fatal(err)
		}
		var ownerID string
		for _, user := range users.Users {
			if user.Username == "owner" {
				ownerID = user.ID
			}
		}
		if ownerID == "" {
			t.Fatal("isolated revocation controller has no owner")
		}
		body, err = json.Marshal(runtimehost.TokenIssueCommand{
			PrincipalID: ownerID, Role: "owner", Scope: "api",
			Label: "Isolated regression controller", LifetimeSeconds: "3600",
		})
		if err != nil {
			t.Fatal(err)
		}
		response = client.Request(t, "POST", "/api/v1/access/tokens/issue", string(body), 200)
		var issued runtimehost.TokenIssuedDTO
		decodeErr = json.NewDecoder(response.Body).Decode(&issued)
		if err := errors.Join(decodeErr, response.Body.Close()); err != nil {
			t.Fatal(err)
		}
		fixture.ControlToken = issued.Token
	}
	body, err = json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "fixture.json")
	if err := os.WriteFile(config, body, 0600); err != nil {
		t.Fatal(err)
	}
	runBrowser(t, scenario, config)
	for path, count := range map[string]int{source: 3, navigationSource: navigationFiles} {
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != count {
			t.Fatal("browser workflow changed the source inventory")
		}
	}
	for path, before := range originals {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(data) != before.hash || !info.ModTime().Equal(before.modified) {
			t.Fatal("browser workflow changed an original photo")
		}
	}
	server.Signal(t, os.Interrupt)
	server.Wait(t)
}

func runBrowser(t *testing.T, scenario, config string) {
	t.Helper()
	profile := t.TempDir()
	chrome := os.Getenv("PICLIB_TEST_BROWSER")
	if chrome == "" {
		chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	}
	if !filepath.IsAbs(chrome) {
		t.Fatal("PICLIB_TEST_BROWSER must be an absolute installed Chrome executable")
	}
	budget := 55 * time.Second
	if scenario == "events" {
		budget = 100 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	command := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--disable-background-networking", "--disable-sync", "--disable-component-update", "--disable-default-apps", "--disable-extensions", "--no-first-run", "--no-default-browser-check", "--remote-debugging-address=127.0.0.1", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
	chromeLogPath := filepath.Join(t.TempDir(), "chrome.log")
	chromeOutput, err := os.OpenFile(chromeLogPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := chromeOutput.Close(); err != nil {
			t.Errorf("close isolated Chrome log: %v", err)
		}
	})
	chromeLog := func() string {
		data, err := os.ReadFile(chromeLogPath)
		if err != nil {
			t.Fatalf("read isolated Chrome log: %v", err)
		}
		return string(data)
	}
	// Chrome helpers may retain inherited descriptors after Browser.close.
	// A file lets Wait observe the browser process, not a lingering log pipe.
	command.Stdout, command.Stderr = chromeOutput, chromeOutput
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var chromeErr error
	go func() { chromeErr = command.Wait(); close(done) }()
	t.Cleanup(func() {
		select {
		case <-done:
			cancel()
			return
		default:
		}
		if err := command.Process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("interrupt isolated Chrome: %v", err)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
		}
		cancel()
	})
	deadline := time.Now().Add(10 * time.Second)
	debuggerReady := false
	for !debuggerReady {
		select {
		case <-done:
			t.Fatalf("isolated Chrome exited before readiness: %v\n%s", chromeErr, chromeLog())
		default:
		}
		portFile, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		// Chrome can create the file before publishing the complete port line.
		if err == nil && strings.Contains(string(portFile), "\n") {
			port, err := strconv.Atoi(strings.Split(string(portFile), "\n")[0])
			if err != nil || port <= 0 || port > 65535 {
				t.Fatal("isolated Chrome published an invalid debugger port")
			}
			probe := &http.Client{Timeout: time.Second}
			response, err := probe.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/json/version")
			if err == nil {
				debuggerReady = response.StatusCode == 200
				if err := response.Body.Close(); err != nil {
					t.Fatal(err)
				}
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("isolated Chrome did not become responsive\n%s", chromeLog())
		}
		if !debuggerReady {
			time.Sleep(20 * time.Millisecond)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	output, err := exec.CommandContext(ctx, node, "browser.mjs", config, profile).CombinedOutput()
	if err != nil {
		t.Fatalf("real browser %s acceptance failed: %v\n%s", scenario, err, output)
	}
	t.Log(string(output))
	select {
	case <-done:
		if chromeErr != nil {
			t.Fatalf("isolated Chrome did not exit cleanly: %v", chromeErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("browser acceptance did not gracefully close the isolated Chrome process")
	}
}
