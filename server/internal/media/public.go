// The assets as the website sees them. The content API uses them.

package media

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// Public is one asset with its newest version.
type Public struct {
	ID                 uuid.UUID
	Kind               string
	FileName, MimeType string
	Size               int64
	// Width and Height are 0 if they are not known.
	Width, Height  int32
	Resizable      bool
	Placeholder    string
	FocusX, FocusY float64
	// Alt has the alternative texts by language.
	Alt map[string]string
	// Path is the path of the file on the server.
	Path string
}

// Shown reads the assets with their alternative texts in the languages, with
// two queries. An ID without an asset is not in the result.
func Shown(
	ctx context.Context, tx pgx.Tx, tenantKey string, ids []uuid.UUID, languages []string,
) (map[uuid.UUID]Public, error) {
	out := map[uuid.UUID]Public{}
	if len(ids) == 0 {
		return out, nil
	}
	q := tenantdb.New(tx)
	rows, err := q.ReadAssets(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the assets: %w", err)
	}
	for _, r := range rows {
		out[r.ID] = Public{
			ID: r.ID, Kind: r.Kind, FileName: r.FileName, MimeType: r.MimeType, Size: r.Size,
			Width: r.Width, Height: r.Height, Resizable: r.Resizable, Placeholder: r.Placeholder,
			FocusX: r.FocusX, FocusY: r.FocusY, Alt: map[string]string{},
			Path: assetURL(tenantKey, r.ID, r.Version, r.FileID, r.FileName),
		}
	}
	texts, err := q.ListAssetTexts(ctx, tenantdb.ListAssetTextsParams{Ids: ids, Locales: languages})
	if err != nil {
		return nil, fmt.Errorf("read the alternative texts: %w", err)
	}
	for _, t := range texts {
		if a, ok := out[t.AssetID]; ok {
			a.Alt[t.Locale] = t.Text
		}
	}
	return out, nil
}
