package content

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// usesPage is the number of uses that ListEntryUses gives.
const usesPage = 50

// Register adds the service of this package to the server. The access rules of
// the methods are in the proto file. It returns the Service.
func Register(rpc *connect.Server, database *db.DB) *Service {
	service := NewService(database)
	cmsyv1connect.RegisterEntryServiceHandler(rpc, entryService{service})
	return service
}

type entryService struct{ content *Service }

func parseID(text string) (uuid.UUID, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil(), rpcerr.Invalid("the ID is wrong")
	}
	return id, nil
}

// caller is the signed-in user. The access check of the server permits only
// users of the tenant.
type caller struct {
	id     uuid.UUID
	editor bool
}

// run does the work of one call in one transaction.
func (s entryService) run(ctx context.Context, fn func(w *work, user caller) error) error {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return err
	}
	if call.User == nil {
		return connect.NewError(connect.CodeUnauthenticated, "sign in first")
	}
	user := caller{
		id:     call.User.ID,
		editor: call.User.Role == cmsyv1.Role_ROLE_EDITOR || call.User.Role == cmsyv1.Role_ROLE_ADMIN,
	}
	return s.content.do(ctx, tenant, func(w *work) error { return fn(w, user) })
}

// change does a change of one entry and gives the entry after it.
func (s entryService) change(
	ctx context.Context, entryID string, fn func(w *work, user caller, id uuid.UUID) error,
) (entry *cmsyv1.Entry, err error) {
	id, err := parseID(entryID)
	if err != nil {
		return nil, err
	}
	err = s.run(ctx, func(w *work, user caller) error {
		if err := fn(w, user, id); err != nil {
			return err
		}
		entry, err = w.entryMessage(ctx, user, id)
		return err
	})
	return entry, err
}

func (s entryService) ListEntries(
	ctx context.Context, req *cmsyv1.ListEntriesRequest,
) (res *cmsyv1.ListEntriesResponse, err error) {
	err = s.run(ctx, func(w *work, _ caller) error {
		res, err = w.list(ctx, req)
		return err
	})
	return res, err
}

func (s entryService) GetEntry(
	ctx context.Context, req *cmsyv1.GetEntryRequest,
) (*cmsyv1.GetEntryResponse, error) {
	var entry *cmsyv1.Entry
	err := s.run(ctx, func(w *work, user caller) error {
		text := req.GetId()
		if single := req.GetSingleTypeId(); single != "" {
			typeID, err := parseID(single)
			if err != nil {
				return err
			}
			t, ok := w.visibleType(typeID)
			if !ok || t.Kind != schema.Single {
				return entryNotFound()
			}
			id, err := w.q.FirstEntry(ctx, typeID)
			if errors.Is(err, pgx.ErrNoRows) {
				return entryNotFound()
			}
			if err != nil {
				return fmt.Errorf("find the entry: %w", err)
			}
			text = id.String()
		}
		id, err := parseID(text)
		if err != nil {
			return err
		}
		entry, err = w.entryMessage(ctx, user, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.GetEntryResponse{Entry: entry}, nil
}

func (s entryService) CreateEntry(
	ctx context.Context, req *cmsyv1.CreateEntryRequest,
) (*cmsyv1.CreateEntryResponse, error) {
	typeID, err := parseID(req.GetTypeId())
	if err != nil {
		return nil, err
	}
	given := uuid.Nil()
	if text := req.GetId(); text != "" {
		if given, err = parseID(text); err != nil {
			return nil, err
		}
	}
	var entry *cmsyv1.Entry
	err = s.run(ctx, func(w *work, user caller) error {
		id, err := w.create(ctx, user.id, typeID, given, req.GetValues())
		if err != nil {
			return err
		}
		entry, err = w.entryMessage(ctx, user, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.CreateEntryResponse{Entry: entry}, nil
}

func (s entryService) SaveEntry(
	ctx context.Context, req *cmsyv1.SaveEntryRequest,
) (*cmsyv1.SaveEntryResponse, error) {
	entry, err := s.change(ctx, req.GetId(), func(w *work, user caller, id uuid.UUID) error {
		return w.save(ctx, user.id, user.editor, id, req.GetRevision(), req.GetChanges(), req.GetRemoveLocales())
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.SaveEntryResponse{Entry: entry}, nil
}

func (s entryService) DeleteEntry(
	ctx context.Context, req *cmsyv1.DeleteEntryRequest,
) (*cmsyv1.DeleteEntryResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	err = s.run(ctx, func(w *work, user caller) error {
		return w.remove(ctx, user.editor, id, req.GetRevision(), req.GetPublished())
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteEntryResponse{}, nil
}

func (s entryService) ListEntryUses(
	ctx context.Context, req *cmsyv1.ListEntryUsesRequest,
) (*cmsyv1.ListEntryUsesResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.ListEntryUsesResponse{}
	err = s.run(ctx, func(w *work, _ caller) error {
		_, t, err := w.entry(ctx, id, forRead)
		if err != nil {
			return err
		}
		found, total, err := w.uses(ctx, t, id, usesPage)
		if err != nil {
			return err
		}
		res.Total = total
		res.Uses, err = w.useMessages(ctx, found)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// useMessages gives the messages of uses. It shows also entries of hidden types,
// because they stop a deletion.
func (w *work) useMessages(ctx context.Context, found []use) ([]*cmsyv1.EntryUse, error) {
	sources := map[uuid.UUID][]uuid.UUID{}
	for _, x := range found {
		if x.typeID != nil {
			sources[*x.typeID] = append(sources[*x.typeID], x.source)
		}
	}
	rows, err := w.summaries(ctx, sources)
	if err != nil {
		return nil, err
	}
	var ids []*uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.updatedBy)
	}
	users, err := w.userNames(ctx, ids...)
	if err != nil {
		return nil, err
	}
	var out []*cmsyv1.EntryUse
	for _, x := range found {
		r, ok := rows[x.source]
		if !ok {
			continue
		}
		out = append(out, &cmsyv1.EntryUse{
			Entry: w.summary(r, users), FieldLabel: w.fieldLabel(x.field),
			InDraft: x.inDraft, InPublished: x.inPublished,
		})
	}
	return out, nil
}

// AssetUses tells which entries use the asset. Package media needs it.
func (s *Service) AssetUses(
	ctx context.Context, tenant db.Tenant, id uuid.UUID,
) (*cmsyv1.ListAssetUsesResponse, error) {
	res := &cmsyv1.ListAssetUsesResponse{}
	err := s.do(ctx, tenant, func(w *work) error {
		exists, err := w.q.AssetExists(ctx, id)
		if err != nil {
			return fmt.Errorf("find the asset: %w", err)
		}
		if !exists {
			return rpcerr.NotFound("asset")
		}
		found, total, err := media.Uses(ctx, w.tx, w.types, id, usesPage)
		if err != nil {
			return err
		}
		uses := make([]use, len(found))
		for i, x := range found {
			uses[i] = use{source: x.Entry, typeID: x.Type, field: x.Field, inDraft: x.InDraft, inPublished: x.InPublished}
		}
		res.Total = total
		res.Uses, err = w.useMessages(ctx, uses)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s entryService) CheckEntry(
	ctx context.Context, req *cmsyv1.CheckEntryRequest,
) (*cmsyv1.CheckEntryResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	var res *cmsyv1.CheckEntryResponse
	err = s.run(ctx, func(w *work, _ caller) error {
		res, err = w.check(ctx, id)
		return err
	})
	return res, err
}

func (s entryService) PublishEntry(
	ctx context.Context, req *cmsyv1.PublishEntryRequest,
) (*cmsyv1.PublishEntryResponse, error) {
	entry, err := s.change(ctx, req.GetId(), func(w *work, _ caller, id uuid.UUID) error {
		return w.publish(ctx, id, req.GetRevision(), req.GetLocales())
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.PublishEntryResponse{Entry: entry}, nil
}

func (s entryService) UnpublishEntry(
	ctx context.Context, req *cmsyv1.UnpublishEntryRequest,
) (*cmsyv1.UnpublishEntryResponse, error) {
	entry, err := s.change(ctx, req.GetId(), func(w *work, _ caller, id uuid.UUID) error {
		return w.unpublish(ctx, id, req.GetRevision(), req.GetLocales())
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.UnpublishEntryResponse{Entry: entry}, nil
}

func (s entryService) SetReady(
	ctx context.Context, req *cmsyv1.SetReadyRequest,
) (*cmsyv1.SetReadyResponse, error) {
	entry, err := s.change(ctx, req.GetId(), func(w *work, user caller, id uuid.UUID) error {
		return w.setReady(ctx, user.id, id, req.GetRevision(), req.GetReady())
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.SetReadyResponse{Entry: entry}, nil
}

func (s entryService) SendBack(
	ctx context.Context, req *cmsyv1.SendBackRequest,
) (*cmsyv1.SendBackResponse, error) {
	entry, err := s.change(ctx, req.GetId(), func(w *work, user caller, id uuid.UUID) error {
		return w.sendBack(ctx, user.id, id, req.GetRevision(), req.GetNote())
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.SendBackResponse{Entry: entry}, nil
}

func (s entryService) ListReady(
	ctx context.Context, req *cmsyv1.ListReadyRequest,
) (*cmsyv1.ListReadyResponse, error) {
	res := &cmsyv1.ListReadyResponse{}
	err := s.run(ctx, func(w *work, _ caller) (err error) {
		res.Items, res.NextPageToken, err = w.listReady(ctx, req.GetPageToken())
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s entryService) ListSentBack(
	ctx context.Context, req *cmsyv1.ListSentBackRequest,
) (*cmsyv1.ListSentBackResponse, error) {
	res := &cmsyv1.ListSentBackResponse{}
	err := s.run(ctx, func(w *work, user caller) (err error) {
		res.Items, res.NextPageToken, err = w.listSentBack(ctx, user.id, req.GetPageToken())
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s entryService) GetReviewCounts(
	ctx context.Context, _ *cmsyv1.GetReviewCountsRequest,
) (res *cmsyv1.GetReviewCountsResponse, err error) {
	err = s.run(ctx, func(w *work, user caller) error {
		res, err = w.counts(ctx, user.id, user.editor)
		return err
	})
	return res, err
}
