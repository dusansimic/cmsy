package media

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// pageSize is the number of assets of a page if the request has none.
const pageSize = 40

type assetService struct {
	library *Library
	entries Entries
}

func assetNotFound() error { return rpcerr.NotFound("asset") }

func assetInUse() error {
	return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE,
		"entries use this asset")
}

// run does the work of one call in one transaction. The content types cannot
// change until it ends.
func (s assetService) run(ctx context.Context, fn func(tx pgx.Tx, viewer Viewer) error) error {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return err
	}
	if call.User == nil {
		return connect.NewError(connect.CodeUnauthenticated, "sign in first")
	}
	viewer := Viewer{
		Tenant: tenant, User: call.User.ID,
		Editor: call.User.Role == cmsyv1.Role_ROLE_EDITOR || call.User.Role == cmsyv1.Role_ROLE_ADMIN,
	}
	return s.library.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error { return fn(tx, viewer) })
}

func parseID(text string) (uuid.UUID, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil(), rpcerr.Invalid("the ID is wrong")
	}
	return id, nil
}

// lockOwn locks the asset for a change and checks that the user can change it.
func lockOwn(ctx context.Context, tx pgx.Tx, viewer Viewer, id uuid.UUID) (tenantdb.Asset, error) {
	a, err := tenantdb.New(tx).LockAsset(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, assetNotFound()
	}
	if err != nil {
		return a, fmt.Errorf("find the asset: %w", err)
	}
	if viewer.Editor {
		return a, nil
	}
	if a.CreatedBy == nil || *a.CreatedBy != viewer.User {
		return a, rpcerr.New(connect.CodePermissionDenied, cmsyv1.ErrorReason_ERROR_REASON_NOT_OWN_ASSET,
			"only an editor can change the asset of another user")
	}
	used, err := usedIn(ctx, tx, id)
	if err != nil {
		return a, err
	}
	if used {
		return a, assetInUse()
	}
	return a, nil
}

func (s assetService) GetAsset(
	ctx context.Context, req *cmsyv1.GetAssetRequest,
) (*cmsyv1.GetAssetResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.GetAssetResponse{}
	err = s.run(ctx, func(tx pgx.Tx, viewer Viewer) error {
		res.Asset, err = describeOne(ctx, tx, viewer, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// cursor is the last asset of a page.
type cursor struct {
	Sort cmsyv1.AssetSort `json:"s"`
	At   time.Time        `json:"t,omitzero"`
	Name string           `json:"n,omitempty"`
	ID   uuid.UUID        `json:"i"`
}

func (c cursor) token() (string, error) {
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(body), nil
}

func readCursor(token string, sort cmsyv1.AssetSort) (*cursor, error) {
	if token == "" {
		return nil, nil
	}
	wrong := rpcerr.Invalid("the page token is wrong")
	body, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, wrong
	}
	var c cursor
	if err := json.Unmarshal(body, &c); err != nil || c.Sort != sort ||
		!utf8.ValidString(c.Name) || strings.ContainsRune(c.Name, 0) || c.At.Year() > 9999 {
		return nil, wrong
	}
	return &c, nil
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// listQuery selects the ID and the sort keys of one page, and one more.
func listQuery(
	req *cmsyv1.ListAssetsRequest, viewer Viewer, types []schema.ContentType, languages []string,
	after *cursor, limit int,
) (string, pgx.NamedArgs) {
	args := pgx.NamedArgs{"limit": limit + 1}
	where := []string{"true"}
	if len(req.GetKinds()) > 0 {
		kinds := []string{}
		for _, k := range req.GetKinds() {
			kinds = append(kinds, string(schema.AssetKinds[k]))
		}
		args["kinds"] = kinds
		where = append(where, "a.kind = ANY(@kinds::text[])")
	}
	if req.GetMine() {
		args["user"] = viewer.User
		where = append(where, "a.created_by = @user")
	}
	if text := req.GetSearch(); text != "" {
		args["pattern"] = "%" + likeEscape.Replace(text) + "%"
		args["languages"] = languages
		where = append(where, `(v.file_name ILIKE @pattern OR EXISTS (SELECT FROM asset_texts t
			WHERE t.asset_id = a.id AND t.locale = ANY(@languages::text[]) AND t.text ILIKE @pattern))`)
	}
	if req.GetUnused() {
		// Postgres reads all uses one time and makes an anti join. With a
		// materialized CTE it takes two times as long.
		where = append(where, "NOT EXISTS (SELECT FROM ("+usedBy(types, anyAsset)+") u WHERE u.asset_id = a.id)")
	}
	order := "a.created_at DESC, a.id DESC"
	if after != nil {
		args["id"] = after.ID
	}
	if req.GetSort() == cmsyv1.AssetSort_ASSET_SORT_NAME {
		order = "lower(v.file_name), a.id"
		if after != nil {
			args["name"] = after.Name
			where = append(where, "(lower(v.file_name), a.id) > (@name::text, @id::uuid)")
		}
	} else if after != nil {
		args["at"] = after.At
		where = append(where, "(a.created_at, a.id) < (@at::timestamptz, @id::uuid)")
	}
	return `SELECT a.id, a.created_at, lower(v.file_name) FROM assets a
	JOIN asset_versions v ON v.asset_id = a.id AND v.version = a.version
	WHERE ` + strings.Join(where, " AND ") + " ORDER BY " + order + " LIMIT @limit", args
}

func (s assetService) ListAssets(
	ctx context.Context, req *cmsyv1.ListAssetsRequest,
) (*cmsyv1.ListAssetsResponse, error) {
	after, err := readCursor(req.GetPageToken(), req.GetSort())
	if err != nil {
		return nil, err
	}
	limit := int(req.GetPageSize())
	if limit <= 0 {
		limit = pageSize
	}
	res := &cmsyv1.ListAssetsResponse{}
	err = s.run(ctx, func(tx pgx.Tx, viewer Viewer) error {
		types, languages, err := schemaOf(ctx, tx)
		if err != nil {
			return err
		}
		sql, args := listQuery(req, viewer, types, languages, after, limit)
		rows, err := tx.Query(ctx, sql, noCache, args)
		if err != nil {
			return fmt.Errorf("list the assets: %w", err)
		}
		found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c cursor, err error) {
			c.Sort = req.GetSort()
			err = row.Scan(&c.ID, &c.At, &c.Name)
			return c, err
		})
		if err != nil {
			return fmt.Errorf("list the assets: %w", err)
		}
		if len(found) > limit {
			found = found[:limit]
			last := found[limit-1]
			if last.Sort == cmsyv1.AssetSort_ASSET_SORT_NAME {
				last.At = time.Time{}
			} else {
				last.Name = ""
			}
			if res.NextPageToken, err = last.token(); err != nil {
				return err
			}
		}
		ids := make([]uuid.UUID, len(found))
		for i, c := range found {
			ids[i] = c.ID
		}
		res.Assets, err = Describe(ctx, tx, viewer, types, languages, ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// setTexts changes the alternative texts of the given languages.
func setTexts(ctx context.Context, tx pgx.Tx, id uuid.UUID, texts []*cmsyv1.AltText, languages []string) error {
	q := tenantdb.New(tx)
	seen := map[string]bool{}
	for _, t := range texts {
		code := t.GetLocale()
		if !slices.Contains(languages, code) {
			return rpcerr.About(connect.CodeAborted, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED, code,
				"the languages changed, load them again")
		}
		if seen[code] {
			return rpcerr.Invalid("a language is in the request two times")
		}
		seen[code] = true
		var err error
		if strings.TrimSpace(t.GetText()) == "" {
			err = q.DeleteAssetText(ctx, tenantdb.DeleteAssetTextParams{AssetID: id, Locale: code})
		} else {
			err = q.SetAssetText(ctx, tenantdb.SetAssetTextParams{AssetID: id, Locale: code, Text: t.GetText()})
		}
		if err != nil {
			return fmt.Errorf("save the alternative text: %w", err)
		}
	}
	return nil
}

func (s assetService) UpdateAsset(
	ctx context.Context, req *cmsyv1.UpdateAssetRequest,
) (*cmsyv1.UpdateAssetResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.UpdateAssetResponse{}
	err = s.run(ctx, func(tx pgx.Tx, viewer Viewer) error {
		a, err := lockOwn(ctx, tx, viewer, id)
		if err != nil {
			return err
		}
		if a.Revision != req.GetRevision() {
			return rpcerr.New(connect.CodeAborted, cmsyv1.ErrorReason_ERROR_REASON_ASSET_CHANGED,
				"somebody else changed the asset, load it again")
		}
		types, languages, err := schemaOf(ctx, tx)
		if err != nil {
			return err
		}
		q := tenantdb.New(tx)
		// The webhooks get an event only for a change that the website shows.
		changed, err := textsChange(ctx, tx, id, req.GetAltTexts())
		if err != nil {
			return err
		}
		if req.FileName != nil {
			name, ok := cleanName(req.GetFileName())
			if !ok {
				return rpcerr.Invalid("the file name is wrong")
			}
			current, err := q.GetAssetFile(ctx, tenantdb.GetAssetFileParams{AssetID: id, Version: a.Version})
			if err != nil {
				return fmt.Errorf("find the file: %w", err)
			}
			fitted := fitName(name, current.MimeType)
			changed = changed || fitted != current.FileName
			err = q.SetAssetFileName(ctx, tenantdb.SetAssetFileNameParams{
				AssetID: id, Version: a.Version, FileName: fitted,
			})
			if err != nil {
				return fmt.Errorf("rename the file: %w", err)
			}
		}
		x, y := a.FocusX, a.FocusY
		if focus := req.GetFocus(); focus != nil {
			x, y = focus.GetX(), focus.GetY()
		}
		changed = changed || x != a.FocusX || y != a.FocusY
		if err := setTexts(ctx, tx, id, req.GetAltTexts(), languages); err != nil {
			return err
		}
		if err := q.UpdateAsset(ctx, tenantdb.UpdateAssetParams{ID: id, FocusX: x, FocusY: y}); err != nil {
			return fmt.Errorf("save the asset: %w", err)
		}
		if changed {
			if err := s.library.announceChange(ctx, tx, viewer.Tenant, id); err != nil {
				return err
			}
		}
		found, err := Describe(ctx, tx, viewer, types, languages, []uuid.UUID{id})
		if err != nil {
			return err
		}
		if len(found) == 1 {
			res.Asset = found[0]
		}
		if changed {
			return recordChange(ctx, tx, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// AssetFilesArgs is the job that removes the files of a deleted asset.
type AssetFilesArgs struct {
	// TenantID also gives the tenant the right to add the job.
	TenantID uuid.UUID `json:"tenant_id"`
	AssetID  uuid.UUID `json:"asset_id"`
}

// Kind is the name of the job in the queue.
func (AssetFilesArgs) Kind() string { return "cmsy.asset_files" }

func (s assetService) DeleteAsset(
	ctx context.Context, req *cmsyv1.DeleteAssetRequest,
) (*cmsyv1.DeleteAssetResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	err = s.run(ctx, func(tx pgx.Tx, viewer Viewer) error {
		a, err := lockOwn(ctx, tx, viewer, id)
		if err != nil {
			return err
		}
		// The lock stops new uses, so the check stays true.
		used, err := usedIn(ctx, tx, id)
		if err != nil {
			return err
		}
		if used {
			return assetInUse()
		}
		q := tenantdb.New(tx)
		file, err := q.GetAssetFile(ctx, tenantdb.GetAssetFileParams{AssetID: id, Version: a.Version})
		if err != nil {
			return fmt.Errorf("find the file: %w", err)
		}
		err = q.DeleteAsset(ctx, id)
		// foreign_key_violation
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23503" {
			return assetInUse()
		}
		if err != nil {
			return fmt.Errorf("delete the asset: %w", err)
		}
		opts := &river.InsertOpts{ScheduledAt: time.Now().Add(db.FileDelay)}
		args := AssetFilesArgs{TenantID: viewer.Tenant.ID, AssetID: id}
		if err := s.library.db.InsertJob(ctx, tx, args, opts); err != nil {
			return err
		}
		return db.AddAuditEvent(ctx, tx, &viewer.Tenant.ID, "asset.deleted", map[string]string{
			"name": file.FileName, "asset": id.String(),
		})
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteAssetResponse{}, nil
}

func (s assetService) ListAssetUses(
	ctx context.Context, req *cmsyv1.ListAssetUsesRequest,
) (*cmsyv1.ListAssetUsesResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	return s.entries.AssetUses(ctx, tenant, id)
}
