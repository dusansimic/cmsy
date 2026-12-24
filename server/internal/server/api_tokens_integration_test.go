//go:build integration

package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

func TestAPITokens(t *testing.T) {
	c := newCMS(t)
	a := c.app
	ctx := context.Background()
	tokens := c.admin.tokens()
	list := func() []*cmsyv1.ApiToken {
		t.Helper()
		res, err := tokens.ListApiTokens(ctx, &cmsyv1.ListApiTokensRequest{})
		must(t, err)
		if !strings.HasSuffix(res.GetApiUrl(), "/api/v1/a") {
			t.Errorf("the address of the API is %q", res.GetApiUrl())
		}
		return res.GetTokens()
	}

	end := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	res, err := tokens.CreateApiToken(ctx, &cmsyv1.CreateApiTokenRequest{
		Name: " Site ", Kind: cmsyv1.ApiTokenKind_API_TOKEN_KIND_PREVIEW, ExpiresAt: timestamppb.New(end),
	})
	must(t, err)
	secret := res.GetSecret()
	if !strings.HasPrefix(secret, "cmsy_pre_") || len(secret) != len("cmsy_pre_")+43 {
		t.Fatalf("the form of the token is wrong, %d characters", len(secret))
	}
	got := list()[0]
	equal(t, "name", got.GetName(), "Site")
	equal(t, "kind", got.GetKind(), cmsyv1.ApiTokenKind_API_TOKEN_KIND_PREVIEW)
	equal(t, "hint", got.GetHint(), secret[len(secret)-4:])
	equal(t, "end", got.GetExpiresAt().AsTime(), end)
	if got.GetCreatedByName() == "" || got.GetLastUsedAt() != nil {
		t.Errorf("creator %q, last use %v", got.GetCreatedByName(), got.GetLastUsedAt())
	}
	if strings.Contains(got.String(), secret) {
		t.Error("the list has the token")
	}

	_, err = tokens.CreateApiToken(ctx, &cmsyv1.CreateApiTokenRequest{
		Name: "  ", Kind: cmsyv1.ApiTokenKind_API_TOKEN_KIND_PUBLISHED,
	})
	wantCode(t, "a name of spaces", err, connect.CodeInvalidArgument)
	_, err = tokens.CreateApiToken(ctx, &cmsyv1.CreateApiTokenRequest{
		Name: "old", Kind: cmsyv1.ApiTokenKind_API_TOKEN_KIND_PUBLISHED,
		ExpiresAt: timestamppb.New(time.Now().Add(-time.Minute)),
	})
	wantCode(t, "an end in the past", err, connect.CodeInvalidArgument)

	// A use writes the time, after the answer.
	c.makeType("page", textField("title"))
	a.read(t, secret, "/content/page")
	var used *timestamppb.Timestamp
	for range 50 {
		if used = list()[0].GetLastUsedAt(); used != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if used == nil {
		t.Fatal("no time of the last use")
	}
	// The next use in the interval does not write.
	a.read(t, secret, "/content/page")
	time.Sleep(200 * time.Millisecond)
	equal(t, "last use", list()[0].GetLastUsedAt().AsTime(), used.AsTime())

	// The limit holds also for requests at the same time.
	var (
		group         sync.WaitGroup
		mu            sync.Mutex
		made, refused int
	)
	for i := range 60 {
		group.Go(func() {
			_, err := tokens.CreateApiToken(ctx, &cmsyv1.CreateApiTokenRequest{
				Name: fmt.Sprintf("t%d", i), Kind: cmsyv1.ApiTokenKind_API_TOKEN_KIND_PUBLISHED,
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case reason(err) == cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED:
				refused++
			default:
				t.Error(err)
			}
		})
	}
	group.Wait()
	all := list()
	if made != 49 || refused != 11 || len(all) != 50 {
		t.Fatalf("%d made, %d refused, %d tokens", made, refused, len(all))
	}

	// A token of another tenant cannot be deleted through this one.
	a.tenant(t, c.root, "b")
	otherAdmin := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	other, err := otherAdmin.tokens().CreateApiToken(ctx, &cmsyv1.CreateApiTokenRequest{
		Name: "b", Kind: cmsyv1.ApiTokenKind_API_TOKEN_KIND_PUBLISHED,
	})
	must(t, err)
	_, err = tokens.DeleteApiToken(ctx, &cmsyv1.DeleteApiTokenRequest{Id: other.GetApiToken().GetId()})
	wantCode(t, "a token of another tenant", err, connect.CodeNotFound)
	_, err = c.root.on("a").tokens().ListApiTokens(ctx, &cmsyv1.ListApiTokensRequest{})
	wantCode(t, "the deployment admin", err, connect.CodePermissionDenied)

	i := slices.IndexFunc(all, func(x *cmsyv1.ApiToken) bool { return x.GetName() == "Site" })
	remove := &cmsyv1.DeleteApiTokenRequest{Id: all[i].GetId()}
	_, err = tokens.DeleteApiToken(ctx, remove)
	must(t, err)
	_, err = tokens.DeleteApiToken(ctx, remove)
	wantCode(t, "a second deletion", err, connect.CodeNotFound)
	if got := a.code(t, secret, "/content/page"); got != "invalid_token" {
		t.Errorf("a deleted token: %s", got)
	}

	events, err := c.admin.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{PageSize: 200})
	must(t, err)
	count := map[string]int{}
	for _, e := range events.GetEvents() {
		if strings.HasPrefix(e.GetAction(), "api_token.") {
			count[e.GetAction()]++
			equal(t, "details", len(e.GetDetails()), 2)
		}
		if strings.Contains(e.String(), "cmsy_p") {
			t.Fatal("an audit event has a token")
		}
	}
	equal(t, "audit events", count, map[string]int{"api_token.created": 50, "api_token.deleted": 1})
	if strings.Contains(a.logs.String(), secret) {
		t.Error("the token is in the log")
	}
}
