package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func TestOfflineUserAdministrationPersistsAndLocks(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	options := bootstrap.Options{Library: root, UserName: "alice", UserRole: "editor", UserPasswordStdin: true}
	password := "synthetic offline test password"
	var output bytes.Buffer
	if err := administerUsers(options, strings.NewReader(password+"\n"), &output); err != nil {
		t.Fatal(err)
	}
	var user runtimehost.PrincipalDTO
	if err := json.Unmarshal(output.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	if user.Username != "alice" || user.ID == "" || user.Revision != "1" || strings.Contains(output.String(), password) || strings.Contains(output.String(), "argon2") {
		t.Fatal(output.String())
	}
	output.Reset()
	if err := administerUsers(bootstrap.Options{Library: root, UsersList: true}, strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	var list runtimehost.PrincipalList
	if err := json.Unmarshal(output.Bytes(), &list); err != nil || len(list.Users) != 2 {
		t.Fatal(list, err)
	}
	options.UserPasswordStdin = false
	options.UserStatus = "disabled"
	options.UserRevision = "1"
	output.Reset()
	if err := administerUsers(options, strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	if err := administerUsers(options, strings.NewReader(""), &output); err == nil {
		t.Fatal("stale revision succeeded")
	}
	store, err := catalog.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	saved, err := store.PrincipalByName(context.Background(), "alice")
	if err != nil || !saved.Disabled || saved.Revision != 2 || saved.Hash == "" {
		t.Fatal(saved.Username, saved.Disabled, saved.Revision, err)
	}
	if err := administerUsers(bootstrap.Options{Library: root, UsersList: true}, strings.NewReader(""), &output); err == nil {
		t.Fatal("offline administration bypassed running library lock")
	}
}
