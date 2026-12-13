package runtimehost

import (
	"context"
	"testing"

	"github.com/otuschhoff/piclib/internal/faceai"
)

func TestOptionalAIProtectedConsentSettingsAndErasureAPI(t *testing.T) {
	h, store, client := productionHost(t)
	h.SetAI(&faceai.Service{Store: store, Library: h.root})
	status := decodeResponse[AIStatusDTO](t, client.call("GET", "/api/v1/ai/status", "", 200))
	if status.Enabled || status.Recognition || status.Ready || status.Embeddings != 0 {
		t.Fatal("AI not disabled/no-download by default", status)
	}

	anonymous := clientFor(t, client.base)
	anonymous.call("GET", "/api/v1/ai/status", "", 401).Body.Close()
	command := AICommand{Action: "configure", ExpectedRevision: status.Revision, Enabled: true}
	client.call("POST", "/api/v1/ai/settings", encoded(t, command), 400).Body.Close()
	command.Action = "download"
	command.Enabled = false
	client.call("POST", "/api/v1/ai/settings", encoded(t, command), 400).Body.Close()
	for _, action := range []string{"erase-embeddings", "erase-all", "remove-models"} {
		command.Action = action
		client.call("POST", "/api/v1/ai/settings", encoded(t, command), 400).Body.Close()
	}
	csrf := client.session.CSRF
	client.session.CSRF = ""
	client.call("POST", "/api/v1/ai/settings", encoded(t, command), 403).Body.Close()
	client.session.CSRF = csrf
	client.call("POST", "/api/v1/ai/queue", `{"requestId":"invalid","files":[]}`, 400).Body.Close()
	if _, err := store.SavePerson(context.Background(), "", "Keep photos, erase annotations", "create", 0); err != nil {
		t.Fatal(err)
	}
	command.Action = "erase-embeddings"
	command.Consent = true
	status = decodeResponse[AIStatusDTO](t, client.call("POST", "/api/v1/ai/settings", encoded(t, command), 200))
	people, _, err := store.People(context.Background(), "")
	if err != nil || len(people) != 1 {
		t.Fatal("embedding erase removed manual identity", err)
	}
	command.Action = "erase-all"
	client.call("POST", "/api/v1/ai/settings", encoded(t, command), 409).Body.Close()
	command.ExpectedRevision = status.Revision
	decodeResponse[AIStatusDTO](t, client.call("POST", "/api/v1/ai/settings", encoded(t, command), 200))
	people, _, err = store.People(context.Background(), "")
	if err != nil || len(people) != 0 {
		t.Fatal("explicit annotation erasure did not remove identities", err)
	}
}
