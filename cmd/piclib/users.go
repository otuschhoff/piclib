package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func administerUsers(options bootstrap.Options, input io.Reader, output io.Writer) (result error) {
	ctx := context.Background()
	store, err := catalog.Open(ctx, options.Library)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	owner, err := store.PrincipalByName(ctx, "owner")
	if err != nil {
		return err
	}
	ctx = catalog.WithAuthority(ctx, catalog.Authority{Principal: owner, Capability: catalog.AdminLibrary, Action: "CLI users"})
	dto := func(p catalog.Principal) runtimehost.PrincipalDTO {
		return runtimehost.PrincipalDTO{ID: string(p.ID), Username: p.Username, Role: p.Role, Disabled: p.Disabled, Revision: strconv.FormatInt(p.Revision, 10)}
	}
	if options.UsersList {
		users, err := store.Principals(ctx)
		if err != nil {
			return err
		}
		out := runtimehost.PrincipalList{Users: []runtimehost.PrincipalDTO{}}
		for _, p := range users {
			out.Users = append(out.Users, dto(p))
		}
		return json.NewEncoder(output).Encode(out)
	}
	p, err := store.PrincipalByName(ctx, options.UserName)
	create := errors.Is(err, catalog.ErrNotFound)
	if err != nil && !create {
		return err
	}
	var revision int64
	if create {
		if options.UserRole == "" || !options.UserPasswordStdin || options.UserRevision != "" {
			return fmt.Errorf("creating a user requires --user-role and --user-password-stdin without a revision")
		}
		p = catalog.Principal{Username: options.UserName, Role: options.UserRole}
	} else {
		revision, err = strconv.ParseInt(options.UserRevision, 10, 64)
		if err != nil || revision != p.Revision {
			return fmt.Errorf("%w: supply current --user-revision from --users-list", catalog.ErrConflict)
		}
		if options.UserRole == "" && options.UserStatus == "" && !options.UserPasswordStdin {
			return fmt.Errorf("specify a role, status or password change")
		}
		if options.UserRole != "" {
			p.Role = options.UserRole
		}
	}
	if options.UserStatus != "" {
		p.Disabled = options.UserStatus == "disabled"
	}
	p.Hash = ""
	if options.UserPasswordStdin {
		data, err := io.ReadAll(io.LimitReader(input, 1027))
		if err != nil {
			return err
		}
		password := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
		p.Hash, err = runtimehost.HashPassword(password)
		if err != nil {
			return err
		}
	}
	if p.ID == owner.ID {
		if options.UserRole != "" || options.UserStatus != "" || p.Hash == "" {
			return fmt.Errorf("owner identity, role and enabled status are fixed; only its password may change")
		}
		credential, err := store.Owner(ctx)
		if err != nil {
			return err
		}
		if err := store.SetOwnerHash(ctx, credential.Revision, p.Hash); err != nil {
			return err
		}
		p, err = store.PrincipalByName(context.Background(), "owner")
		if err != nil {
			return err
		}
	} else {
		p, err = store.SavePrincipal(ctx, p, revision)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(output).Encode(dto(p))
}
