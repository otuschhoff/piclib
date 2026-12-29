package runtimehost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func namedLogin(t *testing.T, c *testClient, name string) {
	t.Helper()
	c.call("POST", "/api/v1/session/login", encoded(t, map[string]string{"username": name, "password": testPassword}), 200).Body.Close()
	c.session = decodeResponse[Session](t, c.call("GET", "/api/v1/session", "", 200))
}

func createNamed(t *testing.T, c *testClient, name, role string) PrincipalDTO {
	t.Helper()
	return decodeResponse[PrincipalDTO](t, c.call("POST", "/api/v1/users", encoded(t, PrincipalCommand{Username: name, Role: role, Password: testPassword}), 200))
}

func TestSharedUsersConcurrentEditsRoleMatrixAndRevocation(t *testing.T) {
	h, s, owner := productionHost(t)
	setupOwner(t, owner)
	alice := createNamed(t, owner, "alice", "editor")
	createNamed(t, owner, "bobby", "editor")
	createNamed(t, owner, "reader", "viewer")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	a, b, v := clientFor(t, h.browser.url), clientFor(t, h.browser.url), clientFor(t, h.browser.url)
	namedLogin(t, a, "alice")
	namedLogin(t, b, "bobby")
	namedLogin(t, v, "reader")
	for _, test := range []struct {
		client *testClient
		role   string
		edit   bool
	}{{a, "editor", true}, {b, "editor", true}, {v, "viewer", false}} {
		caps := decodeResponse[Capabilities](t, test.client.call("GET", "/api/v1/capabilities", "", 200))
		if caps.AccessRole != test.role || caps.CanEdit != test.edit || caps.CanManageUsers || caps.PrincipalID == "" || caps.CanSetupOwner || caps.CanAuthorizeRoots {
			t.Fatal(caps)
		}
		test.client.call("GET", "/api/v1/library/photos", "", 200).Body.Close()
		test.client.call("GET", "/api/v1/users", "", 403).Body.Close()
		test.client.call("GET", "/api/v1/users/audit", "", 403).Body.Close()
		for _, path := range []string{"users", "account/setup", "account/password", "roots/manage", "operations/approval", "operations/undo", "operations/recovery/items", "operations/recovery/purge", "duplicates/cleanup", "duplicates/cleanup/preview", "duplicates/cleanup/batch", "duplicates/cleanup/clone", "duplicates/cleanup/similar", "duplicates/cleanup/similar/batch", "ai/config", "maps/provider", "preservation/backups", "sync/apply", "library/timezone", "unrecognized/new-admin-command", "annotations/new-admin-command", "albums/new-admin-command", "uploads/new-admin-command", "jobs/new-admin-command", "jobs/1/new-admin-command", "scans/entries/1/new-admin-command"} {
			test.client.call("POST", "/api/v1/"+path, `{}`, 403).Body.Close()
		}
		for _, path := range []string{"library/photos/1/new-admin-read", "media/files/1/new-admin-read", "annotations/photos/1/new-admin-read", "albums/1/new-admin-read", "jobs/1/new-admin-read", "scans/1/new-admin-read", "uploads/1/new-admin-read", "operations/1/new-admin-read"} {
			test.client.call("GET", "/api/v1/"+path, "", 403).Body.Close()
		}
	}
	for _, path := range []string{"annotations/save", "albums", "editions/edit", "people/edit", "uploads", "imports/preview", "organization/apply", "scans/start", "jobs/verify", "library/photos/1/metadata"} {
		v.call("POST", "/api/v1/"+path, `{}`, 403).Body.Close()
	}
	a.call("POST", "/api/v1/albums", `{}`, 400).Body.Close()
	v.call("POST", "/api/v1/annotations/preview", `{"source":"**read**","format":"markdown"}`, 200).Body.Close()
	photo, err := s.CreatePhoto(context.Background(), "shared")
	if err != nil {
		t.Fatal(err)
	}
	command := CommentCommand{Action: "create", PhotoID: string(photo.ID), ExpectedRevision: "1", Source: "not lost", Format: "plain"}
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var work sync.WaitGroup
	for _, client := range []*testClient{a, b} {
		work.Add(1)
		go func() {
			defer work.Done()
			<-start
			body, _ := json.Marshal(command)
			req, _ := http.NewRequest("POST", client.base+"/api/v1/annotations/save", strings.NewReader(string(body)))
			req.Header.Set("Origin", client.base)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Piclib-CSRF", client.session.CSRF)
			res, err := client.client.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			statuses <- res.StatusCode
		}()
	}
	close(start)
	work.Wait()
	close(statuses)
	success, conflicts := 0, 0
	for status := range statuses {
		if status == 200 {
			success++
		} else if status == 409 {
			conflicts++
		} else {
			t.Fatal("unexpected simultaneous editor result", status)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal(success, conflicts)
	}
	comments := decodeResponse[CommentList](t, v.call("GET", "/api/v1/annotations/photos/"+string(photo.ID), "", 200))
	if len(comments.Comments) != 1 || (comments.Comments[0].Author != "alice" && comments.Comments[0].Author != "bobby") {
		t.Fatal(comments)
	}
	end := eventEnd(t, a)
	owner.call("POST", "/api/v1/users", encoded(t, PrincipalCommand{ID: alice.ID, Username: alice.Username, Role: "viewer", ExpectedRevision: alice.Revision}), 200).Body.Close()
	awaitEventEnd(t, end)
	a.call("GET", "/api/v1/library", "", 401).Body.Close()
	owner.call("POST", "/api/v1/users", encoded(t, PrincipalCommand{ID: alice.ID, Username: alice.Username, Role: "editor", ExpectedRevision: alice.Revision}), 409).Body.Close()
	namedLogin(t, a, "alice")
	a.call("POST", "/api/v1/annotations/save", encoded(t, command), 403).Body.Close()
	b.call("GET", "/api/v1/library", "", 200).Body.Close()
	audit := decodeResponse[AuditList](t, owner.call("GET", "/api/v1/users/audit", "", 200))
	found := false
	for _, event := range audit.Events {
		if strings.Contains(event.Action, "annotations/save") && strings.Contains(event.Action, "photoId="+string(photo.ID)) {
			found = true
		}
	}
	if !found {
		t.Fatal("missing actor/resource attribution", audit)
	}
}

func TestNamedSessionQuotaDoesNotBlockAnotherPrincipal(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	createNamed(t, owner, "reader", "viewer")
	createNamed(t, owner, "second", "viewer")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	var clients []*testClient
	for range 4 {
		c := clientFor(t, h.browser.url)
		namedLogin(t, c, "reader")
		clients = append(clients, c)
	}
	extra := clientFor(t, h.browser.url)
	extra.call("POST", "/api/v1/session/login", encoded(t, map[string]string{"username": "reader", "password": testPassword}), 429).Body.Close()
	namedLogin(t, clientFor(t, h.browser.url), "second")
	clients[0].call("POST", "/api/v1/session/logout", `{}`, 200).Body.Close()
	namedLogin(t, extra, "reader")
}

func TestUserRequestAdmissionIsPerPrincipal(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	user := createNamed(t, owner, "reader", "viewer")
	other := createNamed(t, owner, "second", "viewer")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	a, b := clientFor(t, h.browser.url), clientFor(t, h.browser.url)
	namedLogin(t, a, user.Username)
	namedLogin(t, b, other.Username)
	eventEnd(t, a)
	eventEnd(t, a)
	a.call("GET", "/api/v1/events", "", 429).Body.Close()
	b.call("GET", "/api/v1/library", "", 200).Body.Close()
	owner.call("POST", "/api/v1/users", encoded(t, PrincipalCommand{ID: user.ID, Username: user.Username, Role: "viewer", Disabled: true, ExpectedRevision: user.Revision}), 200).Body.Close()
	a.call("GET", "/api/v1/library", "", 401).Body.Close()
	a.call("POST", "/api/v1/session/login", encoded(t, map[string]string{"username": user.Username, "password": testPassword}), 401).Body.Close()
	a.call("POST", "/api/v1/session/login", encoded(t, map[string]string{"username": "unknown-user", "password": testPassword}), 401).Body.Close()
}
