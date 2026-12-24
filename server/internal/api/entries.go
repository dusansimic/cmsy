// The routes of the entries: /content/{type} and /content/{type}/{id}.

package api

import (
	"context"
	"encoding/json/jsontext"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// consistentTries is how many times an answer is read again when the website
// changed during the read.
const consistentTries = 3

// contentType finds the type of the path, if the request can read it.
func (c *call) contentType() (schema.ContentType, error) {
	t, ok := c.types.contentByName(c.request.PathValue("type"))
	switch {
	case ok:
		return t, nil
	case c.anonymous():
		return t, tokenRequired()
	default:
		return t, notFound("There is no such content type.")
	}
}

// request is what a request of entries asks for.
type request struct {
	params
	typ     schema.ContentType
	reader  *content.Reader
	fields  []schema.Field
	include include
}

// entriesRequest checks the access and then the parameters.
func (c *call) entriesRequest(t schema.ContentType, allowed []string, maxRows int) (request, error) {
	out := request{typ: t}
	// Before the other parameters, so that they tell nothing without the right.
	if c.request.URL.Query().Get(paramStatus) == statusDraft {
		if c.anonymous() {
			return out, tokenRequired()
		}
		if c.kind != kindPreview {
			return out, newProblem(403, codePreviewRequired, "Drafts need a preview token.")
		}
	}
	var err error
	if out.params, err = parseParams(c.request.URL.RawQuery, allowed, maxRows); err != nil {
		return out, err
	}
	out.reader, err = c.site.View(content.View{
		Draft: out.draft, Locale: out.locale, Fallback: out.fallback, Anonymous: c.anonymous(),
	})
	if err != nil {
		return out, err
	}
	out.fields = visible(t)
	if out.params.fields != nil {
		if out.fields, err = selectFields(out.fields, out.params.fields); err != nil {
			return out, err
		}
	}
	if out.include, err = parseInclude(c.types, out.fields, out.params.include); err != nil {
		return out, err
	}
	return out, nil
}

// selectFields keeps the fields with the names, in the order of the type.
func selectFields(fields []schema.Field, names []string) ([]schema.Field, error) {
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	out := []schema.Field{}
	for _, f := range fields {
		if wanted[f.Name] {
			out = append(out, f)
			delete(wanted, f.Name)
		}
	}
	for _, name := range names {
		if wanted[name] {
			return nil, wrongParameter(paramFields, "The type does not have one of the fields.")
		}
	}
	return out, nil
}

// renderer makes a renderer for an answer of at most max bytes.
func (c *call) renderer(req request, limit int) *renderer {
	return newRenderer(req.reader, c.types, req.richText, c.baseURL, c.room, limit)
}

// consistent makes a reply with read. If the website changed during the read,
// it reads again, so that the parts of an answer agree. Drafts can change at any
// time.
func (c *call) consistent(ctx context.Context, draft bool, read func() (reply, error)) (reply, error) {
	if draft {
		out, err := read()
		out.cache = cacheNone
		return out, err
	}
	before, err := c.site.Feed(ctx)
	if err != nil {
		return reply{}, err
	}
	for try := 1; ; try++ {
		out, err := read()
		if err != nil {
			return reply{}, err
		}
		after, err := c.site.Feed(ctx)
		if err != nil {
			return reply{}, err
		}
		if after.Last == before.Last {
			return out, nil
		}
		if try == consistentTries {
			out.cache = cacheNone
			return out, nil
		}
		before = after
	}
}

type listBody struct {
	Data       []jsontext.Value `json:"data"`
	NextCursor *string          `json:"next_cursor"`
}

// entry gives the reply of one entry. Without includes it can be larger than
// other answers, so that each entry can be read.
func (c *call) entry(ctx context.Context, req request, id uuid.UUID) (reply, error) {
	limit := maxEntryAnswer
	if len(req.include) > 0 {
		limit = maxAnswer
	}
	r := c.renderer(req, limit)
	var body jsontext.Value
	err := r.walk(ctx, req.typ, []uuid.UUID{id}, req.fields, req.include,
		func(_ uuid.UUID, e *entryJSON) (bool, error) {
			if e == nil {
				return false, notFound("There is no such entry.")
			}
			if err := r.include(e); err != nil {
				return false, err
			}
			var err error
			body, err = r.encode(ctx, e, limit-1)
			return false, err
		})
	if err != nil {
		return reply{}, err
	}
	return c.reply(ctx, body)
}

// list answers /content/{type}. For a type of the kind single it gives the
// entry itself.
func (h *Handler) list(ctx context.Context, c *call) (reply, error) {
	t, err := c.contentType()
	if err != nil {
		return reply{}, err
	}
	if t.Kind == schema.Single {
		req, err := c.entriesRequest(t, entryParams, 0)
		if err != nil {
			return reply{}, err
		}
		return c.consistent(ctx, req.draft, func() (reply, error) {
			page, err := req.reader.List(ctx, t, content.ListRequest{Limit: 1})
			if err != nil {
				return reply{}, err
			}
			if len(page.IDs) == 0 {
				return reply{}, notFound("There is no such entry.")
			}
			return c.entry(ctx, req, page.IDs[0])
		})
	}

	req, err := c.entriesRequest(t, listParams, maxLimit)
	if err != nil {
		return reply{}, err
	}
	list := content.ListRequest{Filters: req.filters, Sort: req.sort, Cursor: req.cursor, Limit: req.limit}
	if list.Limit == 0 {
		list.Limit = defaultLimit
	}
	return c.consistent(ctx, req.draft, func() (reply, error) {
		page, err := req.reader.List(ctx, t, list)
		if err != nil {
			return reply{}, err
		}
		r := c.renderer(req, maxAnswer)
		body := listBody{Data: []jsontext.Value{}}
		left := maxAnswer - envelope
		err = r.walk(ctx, t, page.IDs, req.fields, req.include, func(_ uuid.UUID, e *entryJSON) (bool, error) {
			if e == nil {
				return true, nil
			}
			if err := r.include(e); err != nil {
				return false, err
			}
			out, err := r.encode(ctx, e, left)
			left -= len(out)
			body.Data = append(body.Data, out)
			return true, err
		})
		if err != nil {
			return reply{}, err
		}
		if page.Next != "" {
			body.NextCursor = &page.Next
		}
		return c.answer(ctx, body, maxAnswer)
	})
}

// single answers /content/{type}/{id}. A type of the kind single does not have
// this path.
func (h *Handler) single(ctx context.Context, c *call) (reply, error) {
	t, err := c.contentType()
	if err != nil {
		return reply{}, err
	}
	id, err := uuid.Parse(c.request.PathValue("id"))
	if err != nil || t.Kind == schema.Single {
		return reply{}, notFound("There is no such entry.")
	}
	req, err := c.entriesRequest(t, entryParams, 0)
	if err != nil {
		return reply{}, err
	}
	return c.consistent(ctx, req.draft, func() (reply, error) { return c.entry(ctx, req, id) })
}
