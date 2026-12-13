package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func administerAccess(options bootstrap.Options, output io.Writer) (result error) {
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
	ctx = catalog.WithAuthority(ctx, catalog.Authority{Principal: owner, Capability: catalog.AdminLibrary, Action: "CLI access"})
	now, encoder := time.Now().Unix(), json.NewEncoder(output)
	if options.AccessList {
		p, err := store.RemotePolicy(ctx)
		if err != nil {
			return err
		}
		tokens, err := store.AccessTokens(ctx)
		if err != nil {
			return err
		}
		devices, err := store.RemoteSessions(ctx, now)
		if err != nil {
			return err
		}
		out := runtimehost.AccessSettingsDTO{Policy: runtimehost.RemotePolicyView(p), Tokens: []runtimehost.AccessTokenDTO{}, Devices: []runtimehost.DeviceDTO{}}
		for _, t := range tokens {
			out.Tokens = append(out.Tokens, runtimehost.AccessTokenView(t))
		}
		for _, d := range devices {
			out.Devices = append(out.Devices, runtimehost.DeviceView(d))
		}
		return encoder.Encode(out)
	}
	if options.AccessTokenIssue != "" {
		p, err := store.PrincipalByName(ctx, options.AccessTokenIssue)
		if err != nil {
			return err
		}
		lifetime := 24 * time.Hour
		if options.AccessLifetime != "" {
			lifetime, err = time.ParseDuration(options.AccessLifetime)
			if err != nil {
				return err
			}
		}
		token := runtimehost.NewAccessSecret()
		t, err := store.IssueAccessToken(ctx, p.ID, options.AccessRole, options.AccessScope, options.AccessLabel, runtimehost.AccessVerifier(token), now+int64(lifetime/time.Second), now)
		if err != nil {
			return err
		}
		return encoder.Encode(runtimehost.TokenIssuedDTO{Token: token, Credential: runtimehost.AccessTokenView(t)})
	}
	if options.AccessTokenRevoke != "" {
		if err := store.RevokeAccessToken(ctx, options.AccessTokenRevoke); err != nil {
			return err
		}
		return encoder.Encode(runtimehost.OK{OK: true})
	}
	if options.AccessDeviceRevoke != "" {
		if err := store.RevokeRemoteSession(ctx, options.AccessDeviceRevoke); err != nil {
			return err
		}
		return encoder.Encode(runtimehost.OK{OK: true})
	}
	revision, err := strconv.ParseInt(options.AccessRevision, 10, 64)
	if err != nil || revision < 1 || strconv.FormatInt(revision, 10) != options.AccessRevision {
		return fmt.Errorf("supply the current --access-revision from --access-list")
	}
	if options.AccessTokenRotate != "" {
		token := runtimehost.NewAccessSecret()
		t, err := store.RotateAccessToken(ctx, options.AccessTokenRotate, runtimehost.AccessVerifier(token), revision, now)
		if err != nil {
			return err
		}
		return encoder.Encode(runtimehost.TokenIssuedDTO{Token: token, Credential: runtimehost.AccessTokenView(t)})
	}
	if options.RemoteSessionMaxAge != "" {
		age, err := time.ParseDuration(options.RemoteSessionMaxAge)
		if err != nil {
			return err
		}
		p, err := store.SetRemotePolicy(ctx, revision, int64(age/time.Second), now)
		if err != nil {
			return err
		}
		return encoder.Encode(runtimehost.RemotePolicyView(p))
	}
	return fmt.Errorf("an offline access action is required")
}
