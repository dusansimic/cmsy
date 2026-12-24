// The change feed: /sync/{type}. A client keeps a copy of the entries of a type
// and asks for the changes after its token.

package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"net/http"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/content"
)

const (
	// maxSince is longer than any token of the feed.
	maxSince = 500
	// outputVersion is the version of the form of an entry in an answer. Raise
	// it if the same stored entry gives another answer, so that each client
	// reads all entries again.
	outputVersion = 1
)

// position is the content of the token of the feed.
type position struct {
	// Origin and Schema tell that the numbers and the form of the entries did
	// not change.
	Origin string `json:"f"`
	Schema int64  `json:"s"`
	// Seq is the number of the last change that the client has.
	Seq int64 `json:"n"`
	// Start is the newest number at the first read.
	Start int64 `json:"t"`
	// Hash is of the parameters.
	Hash string `json:"h"`
}

func (p position) token() string {
	// Numbers and strings always have a JSON form.
	body, _ := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(body)
}

func readPosition(token string) (position, bool) {
	var out position
	if len(token) > maxSince {
		return out, false
	}
	body, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || json.Unmarshal(body, &out) != nil {
		return out, false
	}
	return out, out.Seq >= 0 && out.Start >= 0
}

// origin names where the numbers and the entries of the answers come from: the
// feed, the table of its counter, the public address of the server, which is in
// the addresses of the files, and the form of the output.
func origin(feed content.Feed, baseURL string) string {
	// Numbers and strings always have a JSON form.
	body, _ := json.Marshal([]any{outputVersion, feed.ID, feed.Table, baseURL})
	return shortHash(body)
}

func shortHash(body []byte) string {
	sum := sha256.Sum256(body)
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// check refuses a position of another origin, of other types, or one whose
// deletions are gone.
func (p position) check(origin string, feed content.Feed, schemaVersion int64) error {
	if p.Origin != origin || p.Schema != schemaVersion || p.Seq > feed.Last ||
		max(p.Seq, p.Start) < feed.RemovedThrough {
		return newProblem(http.StatusGone, codeSyncExpired,
			"The token is too old. Remove your copy and read all entries again, without since.")
	}
	return nil
}

type syncBody struct {
	Data    []jsontext.Value `json:"data"`
	Deleted []uuid.UUID      `json:"deleted"`
	Next    string           `json:"next"`
	More    bool             `json:"more"`
}

func (h *Handler) sync(ctx context.Context, c *call) (reply, error) {
	t, err := c.contentType()
	if err != nil {
		return reply{}, err
	}
	req, err := c.entriesRequest(t, syncParams, maxSyncLimit)
	if err != nil {
		return reply{}, err
	}
	rows := req.limit
	if rows == 0 {
		rows = defaultSyncLimit
	}

	// Before the rows: every change up to the last number is visible to them.
	feed, err := c.site.Feed(ctx)
	if err != nil {
		return reply{}, err
	}
	// Strings and booleans always have a JSON form.
	body, _ := json.Marshal([]any{t.ID, req.reader.Locale(), req.fallback, req.richText, req.params.fields, c.anonymous()})
	next := position{
		Origin: origin(feed, c.baseURL), Schema: c.site.SchemaVersion(), Start: feed.Last, Hash: shortHash(body),
	}
	if req.since != "" {
		since, ok := readPosition(req.since)
		if !ok {
			return reply{}, wrongParameter(paramSince, "The token is wrong.")
		}
		if err := since.check(next.Origin, feed, next.Schema); err != nil {
			return reply{}, err
		}
		if since.Hash != next.Hash {
			return reply{}, wrongParameter(paramSince, "The token is of a request with other parameters.")
		}
		next.Seq, next.Start = since.Seq, since.Start
	}

	// One more row shows if there are more changes.
	changes, err := c.site.Changes(ctx, t, next.Seq, int32(rows+1))
	if err != nil {
		return reply{}, err
	}
	out := syncBody{Data: []jsontext.Value{}, Deleted: []uuid.UUID{}}
	if len(changes) > rows {
		changes, out.More = changes[:rows], true
	}
	ids := make([]uuid.UUID, len(changes))
	for i, change := range changes {
		ids[i] = change.ID
	}
	// One entry of a page can be as large as an entry that is read alone, so
	// that a client always gets on. More entries make at most maxAnswer.
	r := c.renderer(req, maxEntryAnswer)
	size, done, stopped := 0, 0, false
	err = r.walk(ctx, t, ids, req.fields, nil, func(id uuid.UUID, e *entryJSON) (bool, error) {
		change := changes[done]
		switch {
		case e != nil:
			body, err := r.encode(ctx, e, maxEntryAnswer-envelope)
			if err != nil {
				return false, err
			}
			if len(out.Data) > 0 && size+len(body) > maxAnswer-envelope {
				stopped = true
				return false, nil
			}
			size += len(body)
			out.Data = append(out.Data, body)
		// A client that reads all entries does not have one that was already
		// gone when it started.
		case change.Seq > next.Start:
			out.Deleted = append(out.Deleted, id)
		}
		next.Seq = change.Seq
		done++
		return true, nil
	})
	if err != nil {
		return reply{}, err
	}
	// The page ended early, so the client asks again.
	out.More = out.More || stopped
	if !out.More {
		next.Seq = max(next.Seq, feed.Last)
	}
	out.Next = next.token()
	answer, err := c.answer(ctx, out, maxEntryAnswer)
	// A cache must not give an old answer: the client would keep an old state.
	// The ETag still saves the body.
	if c.anonymous() {
		answer.cache = cacheSync
	}
	return answer, err
}
