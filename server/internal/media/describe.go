// The messages of assets.

package media

import (
	"context"
	"fmt"
	"slices"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// Viewer is who reads assets.
type Viewer struct {
	Tenant db.Tenant
	User   uuid.UUID
	// Editor is true for an editor and an admin.
	Editor bool
}

// Describe gives the messages of the assets in the order of ids. An ID without
// an asset is not in the result. types are all content types, and languages the
// visible languages.
func Describe(
	ctx context.Context, tx pgx.Tx, viewer Viewer, types []schema.ContentType, languages []string, ids []uuid.UUID,
) ([]*cmsyv1.Asset, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	q := tenantdb.New(tx)
	rows, err := q.ReadAssets(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the assets: %w", err)
	}
	texts, err := q.ListAssetTexts(ctx, tenantdb.ListAssetTextsParams{Ids: ids, Locales: languages})
	if err != nil {
		return nil, fmt.Errorf("read the alternative texts: %w", err)
	}
	used, err := inUse(ctx, tx, types, ids)
	if err != nil {
		return nil, err
	}
	var creators []uuid.UUID
	for _, r := range rows {
		if r.CreatedBy != nil && !slices.Contains(creators, *r.CreatedBy) {
			creators = append(creators, *r.CreatedBy)
		}
	}
	users, err := platformdb.New(tx).ListUserNames(ctx, platformdb.ListUserNamesParams{
		TenantID: viewer.Tenant.ID, Ids: creators,
	})
	if err != nil {
		return nil, fmt.Errorf("read the names of the users: %w", err)
	}
	names := map[uuid.UUID]string{}
	for _, u := range users {
		names[u.ID] = u.Name
	}

	byID := map[uuid.UUID]*cmsyv1.Asset{}
	for _, r := range rows {
		mine := r.CreatedBy != nil && *r.CreatedBy == viewer.User
		a := &cmsyv1.Asset{
			Id: r.ID.String(), Version: r.Version, Revision: r.Revision,
			Kind:     schema.AssetKindToProto(schema.AssetKind(r.Kind)),
			FileName: r.FileName, MimeType: r.MimeType, Size: r.Size, Width: r.Width, Height: r.Height,
			Url:       assetURL(viewer.Tenant.Key, r.ID, r.Version, r.FileID, r.FileName),
			Resizable: r.Resizable, Placeholder: r.Placeholder,
			Focus:     &cmsyv1.FocusPoint{X: r.FocusX, Y: r.FocusY},
			CreatedAt: timestamppb.New(r.CreatedAt), Mine: mine,
			CanChange: viewer.Editor || mine && !used[r.ID], InUse: used[r.ID],
		}
		if r.CreatedBy != nil {
			a.CreatedByName = names[*r.CreatedBy]
		}
		byID[r.ID] = a
	}
	for _, t := range texts {
		if a := byID[t.AssetID]; a != nil {
			a.AltTexts = append(a.AltTexts, &cmsyv1.AltText{Locale: t.Locale, Text: t.Text})
		}
	}
	out := make([]*cmsyv1.Asset, 0, len(ids))
	for _, id := range ids {
		if a := byID[id]; a != nil {
			out = append(out, a)
		}
	}
	return out, nil
}

// schemaOf reads the content types and the visible languages.
func schemaOf(ctx context.Context, tx pgx.Tx) ([]schema.ContentType, []string, error) {
	types, err := schema.Load(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	locales, err := tenantdb.New(tx).ListLocales(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list the languages: %w", err)
	}
	languages := []string{}
	for _, l := range locales {
		if !l.Hidden {
			languages = append(languages, l.Code)
		}
	}
	return types, languages, nil
}

// describeOne gives the message of one asset.
func describeOne(ctx context.Context, tx pgx.Tx, viewer Viewer, id uuid.UUID) (*cmsyv1.Asset, error) {
	types, languages, err := schemaOf(ctx, tx)
	if err != nil {
		return nil, err
	}
	found, err := Describe(ctx, tx, viewer, types, languages, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, assetNotFound()
	}
	return found[0], nil
}
