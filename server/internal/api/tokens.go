// The ApiTokenService. Only the admins of a tenant use it.

package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

const (
	// maxTokens is the limit of one tenant.
	maxTokens = 50

	kindPublished = "published"
	kindPreview   = "preview"

	// The prefixes help the scanners that find secrets in code.
	prefixPublished = "cmsy_pub_"
	prefixPreview   = "cmsy_pre_"

	hintLength = 4
)

var tokenKinds = map[string]cmsyv1.ApiTokenKind{
	kindPublished: cmsyv1.ApiTokenKind_API_TOKEN_KIND_PUBLISHED,
	kindPreview:   cmsyv1.ApiTokenKind_API_TOKEN_KIND_PREVIEW,
}

type tokenService struct {
	db        *db.DB
	publicURL *url.URL
}

// Register adds the ApiTokenService to the server.
func Register(rpc *connect.Server, database *db.DB, publicURL *url.URL) {
	cmsyv1connect.RegisterApiTokenServiceHandler(rpc, tokenService{db: database, publicURL: publicURL})
}

// newToken makes a token of the kind.
func newToken(kind string) (token string, hash []byte) {
	prefix := prefixPublished
	if kind == kindPreview {
		prefix = prefixPreview
	}
	random, _ := auth.NewToken()
	token = prefix + random
	return token, auth.HashToken(token)
}

// hasTokenForm tells if a text can be a token.
func hasTokenForm(token string) bool {
	return strings.HasPrefix(token, prefixPublished) || strings.HasPrefix(token, prefixPreview)
}

// apiURL is the address of the content API of a tenant.
func apiURL(publicURL *url.URL, slug string) string {
	return publicURL.Scheme + "://" + publicURL.Host + basePath + slug
}

// run does the work of a call in one transaction of the tenant.
func (s tokenService) run(
	ctx context.Context, fn func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error,
) error {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return err
	}
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return fn(tx, platformdb.New(tx), tenant) })
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func tokenMessage(row platformdb.PlatformApiToken, createdBy string) *cmsyv1.ApiToken {
	return &cmsyv1.ApiToken{
		Id: row.ID.String(), Name: row.Name, Kind: tokenKinds[row.Kind], Hint: row.Hint,
		CreatedAt: timestamppb.New(row.CreatedAt), CreatedByName: createdBy,
		ExpiresAt: optionalTime(row.ExpiresAt), LastUsedAt: optionalTime(row.LastUsedAt),
	}
}

func (s tokenService) ListApiTokens( //nolint:revive // The generated interface has this name.
	ctx context.Context, _ *cmsyv1.ListApiTokensRequest,
) (*cmsyv1.ListApiTokensResponse, error) {
	res := &cmsyv1.ListApiTokensResponse{}
	err := s.run(ctx, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		res.ApiUrl = apiURL(s.publicURL, tenant.Slug)
		rows, err := q.ListAPITokens(ctx, tenant.ID)
		if err != nil {
			return fmt.Errorf("list the tokens: %w", err)
		}
		for _, r := range rows {
			res.Tokens = append(res.Tokens, tokenMessage(platformdb.PlatformApiToken{
				ID: r.ID, Name: r.Name, Kind: r.Kind, Hint: r.Hint, CreatedAt: r.CreatedAt,
				ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt,
			}, r.CreatedByName))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s tokenService) CreateApiToken( //nolint:revive // The generated interface has this name.
	ctx context.Context, req *cmsyv1.CreateApiTokenRequest,
) (*cmsyv1.CreateApiTokenResponse, error) {
	name := strings.TrimSpace(req.GetName())
	if name == "" {
		return nil, rpcerr.Invalid("enter a name")
	}
	kind := kindPublished
	if req.GetKind() == cmsyv1.ApiTokenKind_API_TOKEN_KIND_PREVIEW {
		kind = kindPreview
	}
	var expires *time.Time
	if req.GetExpiresAt() != nil {
		at := req.GetExpiresAt().AsTime()
		expires = &at
	}
	token, hash := newToken(kind)
	// The access rule needs a signed-in user.
	user := auth.CallFrom(ctx).User

	res := &cmsyv1.CreateApiTokenResponse{Secret: token}
	err := s.run(ctx, func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		if err := q.LockAPITokens(ctx, tenant.Key); err != nil {
			return fmt.Errorf("lock the tokens: %w", err)
		}
		count, err := q.CountAPITokens(ctx, tenant.ID)
		if err != nil {
			return fmt.Errorf("count the tokens: %w", err)
		}
		if count >= maxTokens {
			return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED,
				"the tenant has too many tokens")
		}
		row, err := q.InsertAPIToken(ctx, platformdb.InsertAPITokenParams{
			TenantID: tenant.ID, Name: name, Kind: kind, TokenHash: hash, Hint: token[len(token)-hintLength:],
			CreatedBy: &user.ID, ExpiresAt: expires,
		})
		if err != nil {
			return fmt.Errorf("add the token: %w", err)
		}
		res.ApiToken = tokenMessage(row, user.Name)
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "api_token.created",
			map[string]string{"name": name, "kind": kind})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s tokenService) DeleteApiToken( //nolint:revive // The generated interface has this name.
	ctx context.Context, req *cmsyv1.DeleteApiTokenRequest,
) (*cmsyv1.DeleteApiTokenResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.Invalid("the ID is wrong")
	}
	err = s.run(ctx, func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		row, err := q.DeleteAPIToken(ctx, platformdb.DeleteAPITokenParams{TenantID: tenant.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("api token")
		}
		if err != nil {
			return fmt.Errorf("delete the token: %w", err)
		}
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "api_token.deleted",
			map[string]string{"name": row.Name, "kind": row.Kind})
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteApiTokenResponse{}, nil
}
