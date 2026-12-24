//go:build integration

package server

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"connectrpc.com/connect/v2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// all reads all pages of a list.
func (c *cms) all(req *cmsyv1.ListEntriesRequest) []*cmsyv1.EntrySummary {
	c.t.Helper()
	var out []*cmsyv1.EntrySummary
	for page := 0; ; page++ {
		res := c.list(req)
		out = append(out, res.GetEntries()...)
		if res.GetNextPageToken() == "" {
			return out
		}
		if len(res.GetEntries()) != int(req.GetPageSize()) || page > 100 {
			c.t.Fatalf("a page with %d entries has a next page", len(res.GetEntries()))
		}
		req.PageToken = res.GetNextPageToken()
	}
}

func titles(list []*cmsyv1.EntrySummary) []string {
	out := []string{}
	for _, e := range list {
		out = append(out, e.GetTitle())
	}
	return out
}

func TestEntryList(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	typ := c.makeType("page", textField("title", translated)).GetId()
	plain := c.makeType("plain", textField("title")).GetId()
	untitled := c.makeType("untitled", textField("code")).GetId()

	// Equal and empty titles, so that the ID must give the order.
	var ids []string
	for i, v := range []map[string]obj{
		{"en": {"title": "b"}},
		{"en": {"title": "b"}},
		{"sr": {"title": "az only"}},
		{"en": {}},
		{"en": {}},
		{"en": {"title": "c 100%_\\"}, "sr": {"title": "Шума"}},
		{"en": {"title": "d"}, "sr": {"title": "aa"}},
	} {
		e := c.mustCreate("page", nil, v)
		ids = append(ids, e.GetId())
		if i < 2 {
			c.mustPublish(e, "en")
		}
	}
	list := func(change func(r *cmsyv1.ListEntriesRequest)) []*cmsyv1.EntrySummary {
		t.Helper()
		req := &cmsyv1.ListEntriesRequest{TypeId: typ, PageSize: 2}
		change(req)
		out := c.all(req)
		seen := map[string]bool{}
		for _, e := range out {
			if seen[e.GetId()] {
				t.Fatal("an entry is on two pages")
			}
			seen[e.GetId()] = true
		}
		return out
	}
	idsOf := func(l []*cmsyv1.EntrySummary) []string {
		var out []string
		for _, e := range l {
			out = append(out, e.GetId())
		}
		return out
	}

	newest := list(func(*cmsyv1.ListEntriesRequest) {})
	want := slices.Clone(ids)
	slices.Reverse(want)
	equal(t, "newest first", idsOf(newest), want)
	oldest := list(func(r *cmsyv1.ListEntriesRequest) { r.Sort = cmsyv1.EntrySort_ENTRY_SORT_UPDATED_ASC })
	equal(t, "oldest first", idsOf(oldest), ids)

	// The title is in the default language, then in any other.
	up := list(func(r *cmsyv1.ListEntriesRequest) { r.Sort = cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC })
	equal(t, "titles", titles(up), []string{"", "", "az only", "b", "b", "c 100%_\\", "d"})
	equal(t, "equal titles", idsOf(up)[3:5], ids[:2])
	down := list(func(r *cmsyv1.ListEntriesRequest) { r.Sort = cmsyv1.EntrySort_ENTRY_SORT_TITLE_DESC })
	reversed := idsOf(up)
	slices.Reverse(reversed)
	equal(t, "titles down", idsOf(down), reversed)

	// With a language: only its entries, with its titles.
	sr := list(func(r *cmsyv1.ListEntriesRequest) {
		r.Locale, r.Sort = "sr", cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC
	})
	equal(t, "titles of sr", titles(sr), []string{"aa", "az only", "Шума"})
	equal(t, "languages", sr[0].GetDraftLocales(), []string{"en", "sr"})
	equal(t, "published languages", len(sr[0].GetPublishedLocales()), 0)

	for search, found := range map[string][]string{
		"B": {"b", "b"}, "%": {"c 100%_\\"}, "_": {"c 100%_\\"}, `\`: {"c 100%_\\"}, "шу": {"c 100%_\\"},
		"A": {"d", "az only"}, "zz": {}, "'; --": {},
	} {
		got := list(func(r *cmsyv1.ListEntriesRequest) { r.Search = search })
		equal(t, "search "+search, titles(got), found)
	}
	published := list(func(r *cmsyv1.ListEntriesRequest) { r.Status = statusPublished })
	equal(t, "published", titles(published), []string{"b", "b"})
	equal(t, "published languages", published[0].GetPublishedLocales(), []string{"en"})
	equal(t, "drafts", len(list(func(r *cmsyv1.ListEntriesRequest) { r.Status = statusDraft })), 5)
	equal(t, "changed", len(list(func(r *cmsyv1.ListEntriesRequest) { r.Status = statusChanged })), 0)
	both := list(func(r *cmsyv1.ListEntriesRequest) {
		r.Status, r.Search, r.Locale = statusDraft, "a", "sr"
	})
	equal(t, "all conditions", titles(both), []string{"aa", "az only"})
	if newest[0].GetUpdatedByName() == "" || newest[0].GetUpdatedAt() == nil || newest[0].GetTypeId() != typ {
		t.Fatalf("summary %v", newest[0])
	}

	// A type without translated fields has no language filter.
	c.mustCreate("plain", obj{"title": "Zed"}, nil)
	c.mustCreate("untitled", obj{"code": "x"}, nil)
	got := c.all(&cmsyv1.ListEntriesRequest{TypeId: plain, Search: "ze", Locale: "sr", PageSize: 2})
	equal(t, "plain", titles(got), []string{"Zed"})
	got = c.all(&cmsyv1.ListEntriesRequest{TypeId: untitled, PageSize: 2, Sort: cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC})
	equal(t, "untitled", titles(got), []string{""})
	equal(t, "untitled search", len(c.all(&cmsyv1.ListEntriesRequest{TypeId: untitled, Search: "x"})), 0)
	c.mustCreate("plain", obj{"title": "Čaj Ђак"}, nil)
	got = c.all(&cmsyv1.ListEntriesRequest{TypeId: plain, Search: "čAJ ђАК"})
	equal(t, "case of other letters", titles(got), []string{"Čaj Ђак"})

	// A token is checked.
	token := c.list(&cmsyv1.ListEntriesRequest{TypeId: typ, PageSize: 2}).GetNextPageToken()
	for _, req := range []*cmsyv1.ListEntriesRequest{
		{TypeId: typ, PageToken: "x"},
		{TypeId: typ, PageToken: token + "A"},
		{TypeId: typ, PageToken: token, Sort: cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC},
	} {
		_, err := c.writer.entries.ListEntries(ctx, req)
		wantCode(t, "token "+req.GetPageToken(), err, connect.CodeInvalidArgument)
	}
}

// The review lists have pages of 50.
func TestEntryReviewPages(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	c.makeType("page", textField("title"))
	c.makeType("post", textField("title"))
	var entries []*cmsyv1.Entry
	var marked []string
	for i := range 53 {
		typ := []string{"page", "post"}[i%2]
		e := c.mustCreate(typ, obj{"title": strconv.Itoa(i)}, nil)
		entries = append(entries, c.ready(c.writer, e, true))
		marked = append(marked, strconv.Itoa(i))
	}
	read := func(sentBack bool) []string {
		t.Helper()
		var out []string
		token := ""
		for {
			var items []*cmsyv1.ReviewItem
			if sentBack {
				res, err := c.writer.entries.ListSentBack(ctx, &cmsyv1.ListSentBackRequest{PageToken: token})
				must(t, err)
				items, token = res.GetItems(), res.GetNextPageToken()
			} else {
				res, err := c.editor.entries.ListReady(ctx, &cmsyv1.ListReadyRequest{PageToken: token})
				must(t, err)
				items, token = res.GetItems(), res.GetNextPageToken()
			}
			for _, item := range items {
				out = append(out, item.GetEntry().GetTitle())
			}
			if token == "" {
				return out
			}
			equal(t, "page", len(items), 50)
		}
	}
	// The oldest mark first.
	equal(t, "ready", read(false), marked)
	for _, e := range entries {
		_, err := c.sendBack(e, "no")
		must(t, err)
	}
	// The newest note first.
	slices.Reverse(marked)
	equal(t, "sent back", read(true), marked)
	equal(t, "ready", len(read(false)), 0)
	_, err := c.editor.entries.ListReady(ctx, &cmsyv1.ListReadyRequest{PageToken: "AAAA"})
	wantCode(t, "token", err, connect.CodeInvalidArgument)
}
