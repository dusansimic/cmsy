package schema

import (
	"context"
	"encoding/json"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// Load reads all content types of the tenant of the transaction, with all
// fields, sorted by label. Use it in InTenantSchema, so that the types cannot
// change between the queries.
func Load(ctx context.Context, tx pgx.Tx) ([]ContentType, error) {
	q := tenantdb.New(tx)
	rows, err := q.ListContentTypes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the content types: %w", err)
	}
	fields, err := q.ListFields(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the fields: %w", err)
	}
	types := make([]ContentType, len(rows))
	index := map[uuid.UUID]int{}
	for i, row := range rows {
		types[i] = ContentType{
			ID: row.ID, Kind: TypeKind(row.Kind), Name: row.Name, Label: row.Label,
			PreviewURL: row.PreviewUrl, Public: row.Public, Hidden: row.Hidden, Revision: row.Revision,
		}
		if row.TitleField != nil {
			types[i].TitleField = *row.TitleField
		}
		index[row.ID] = i
	}
	for _, row := range fields {
		f := Field{
			ID: row.ID, Name: row.Name, Label: row.Label, Help: row.Help, Kind: FieldKind(row.Kind),
			Required: row.Required, Translated: row.Translated, Hidden: row.Hidden,
		}
		if err := json.Unmarshal(row.Settings, &f.Settings); err != nil {
			return nil, fmt.Errorf("read the settings of the field %s: %w", row.ID, err)
		}
		t := &types[index[row.TypeID]]
		t.Fields = append(t.Fields, f)
	}
	return types, nil
}

// save writes the definition of a type after its tables are changed. current is
// nil for a new type.
func save(ctx context.Context, tx pgx.Tx, current *ContentType, next ContentType, deleted []uuid.UUID) error {
	q := tenantdb.New(tx)
	var title *uuid.UUID
	if next.TitleField != uuid.Nil() {
		title = &next.TitleField
	}
	var err error
	if current == nil {
		err = q.InsertContentType(ctx, tenantdb.InsertContentTypeParams{
			ID: next.ID, Kind: string(next.Kind), Name: next.Name, Label: next.Label, TitleField: title,
			PreviewUrl: next.PreviewURL, Public: next.Public, Hidden: next.Hidden,
		})
	} else {
		err = q.UpdateContentType(ctx, tenantdb.UpdateContentTypeParams{
			ID: next.ID, Name: next.Name, Label: next.Label, TitleField: title,
			PreviewUrl: next.PreviewURL, Public: next.Public, Hidden: next.Hidden, Revision: next.Revision,
		})
	}
	if err != nil {
		return fmt.Errorf("save the content type: %w", err)
	}
	if len(deleted) > 0 {
		// The links of the fields go with them.
		if err := q.DeleteFields(ctx, tenantdb.DeleteFieldsParams{TypeID: next.ID, Ids: deleted}); err != nil {
			return fmt.Errorf("delete the fields: %w", err)
		}
	}
	for i, f := range next.Fields {
		settings, err := json.Marshal(f.Settings)
		if err != nil {
			return err
		}
		row := tenantdb.InsertFieldParams{
			ID: f.ID, TypeID: next.ID, Name: f.Name, Label: f.Label, Help: f.Help, Kind: string(f.Kind),
			Required: f.Required, Translated: f.Translated, Hidden: f.Hidden,
			Position: int32(i),
			Settings: settings,
		}
		existed := false
		if current != nil {
			_, existed = current.Field(f.ID)
		}
		if existed {
			err = q.UpdateField(ctx, tenantdb.UpdateFieldParams{
				ID: row.ID, TypeID: row.TypeID, Name: row.Name, Label: row.Label, Help: row.Help, Kind: row.Kind,
				Required: row.Required, Translated: row.Translated, Hidden: row.Hidden,
				Position: row.Position, Settings: row.Settings,
			})
		} else {
			err = q.InsertField(ctx, row)
		}
		if err != nil {
			return fmt.Errorf("save the field %s: %w", f.Name, err)
		}
	}
	return nil
}
