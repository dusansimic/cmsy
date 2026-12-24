//go:build integration

// The change feed of the content API.
package server

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/testenv"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

// feed is a client that keeps a copy of the entries of one type.
type feed struct {
	a      *app
	token  string
	path   string
	params []string
	since  string
	// entries are the copies by ID, as JSON.
	entries map[string]string
}

func (a *app) feed(token, typ string, params ...string) *feed {
	return &feed{a: a, token: token, path: "/sync/" + typ, params: params, entries: map[string]string{}}
}

func (f *feed) address(limit int) string {
	params := slices.Clone(f.params)
	if f.since != "" {
		params = append(params, "since", f.since)
	}
	if limit > 0 {
		params = append(params, "limit", strconv.Itoa(limit))
	}
	return f.path + query(params...)
}

// page reads one answer and applies it to the copy. It returns the titles of
// the changed entries and the IDs of the deleted ones. It can run in any
// goroutine.
func (f *feed) page(t testing.TB, limit int) (changed, deleted []string, more bool) {
	t.Helper()
	res := f.a.apiGet(t, f.token, f.address(limit))
	var body struct {
		Data    []obj    `json:"data"`
		Deleted []string `json:"deleted"`
		Next    string   `json:"next"`
		More    bool     `json:"more"`
	}
	if res.status != 200 || json.Unmarshal(res.body, &body) != nil {
		t.Errorf("GET %s: %d %s", f.address(limit), res.status, res.body)
		return nil, nil, false
	}
	for _, e := range body.Data {
		text, err := json.Marshal(e)
		if err != nil {
			t.Error(err)
		}
		f.entries[e["id"].(string)] = string(text)
		title, _ := fieldsOf(e)["title"].(string)
		changed = append(changed, title)
	}
	for _, id := range body.Deleted {
		delete(f.entries, id)
	}
	f.since = body.Next
	return changed, body.Deleted, body.More
}

// read reads all changes. The titles are sorted.
func (f *feed) read(t testing.TB) (changed, deleted []string) {
	t.Helper()
	for more := true; more; {
		var c, d []string
		c, d, more = f.page(t, 0)
		changed, deleted = append(changed, c...), append(deleted, d...)
	}
	slices.Sort(changed)
	return changed, deleted
}

// status gives the problem of the next request.
func (f *feed) status(t testing.TB) string {
	t.Helper()
	return f.a.code(t, f.token, f.address(0))
}

// full reads all entries of the type with /content.
func (f *feed) full(t testing.TB) map[string]string {
	t.Helper()
	out := map[string]string{}
	params := append(slices.Clone(f.params), "limit", "7")
	path := "/content/" + strings.TrimPrefix(f.path, "/sync/")
	for cursor := ""; ; {
		next := params
		if cursor != "" {
			next = append(slices.Clone(params), "cursor", cursor)
		}
		page := f.a.read(t, f.token, path+query(next...))
		for _, e := range data(page) {
			text, err := json.Marshal(e)
			must(t, err)
			out[e["id"].(string)] = string(text)
		}
		if cursor, _ = page["next_cursor"].(string); cursor == "" {
			return out
		}
	}
}

// same checks that the copy is equal to the entries of /content.
func (f *feed) same(t testing.TB, step string) {
	t.Helper()
	full := f.full(t)
	for id, want := range full {
		if got := f.entries[id]; got != want {
			t.Errorf("%s: %s %v: the copy of %s is %.300s, want %.300s", step, f.path, f.params, id, got, want)
		}
	}
	for id, got := range f.entries {
		if _, ok := full[id]; !ok {
			t.Errorf("%s: %s %v: the copy has %s: %.300s", step, f.path, f.params, id, got)
		}
	}
}

func TestAPISync(t *testing.T) {
	s := newSite(t)
	a := s.app
	ctx := context.Background()
	wantFeed := func(step string, f *feed, changed []string, deleted ...string) {
		t.Helper()
		got, gone := f.read(t)
		slices.Sort(gone)
		slices.Sort(deleted)
		slices.Sort(changed)
		if !slices.Equal(got, changed) || !slices.Equal(gone, deleted) {
			t.Errorf("%s: changed %q deleted %q, want %q and %q", step, got, gone, changed, deleted)
		}
		f.same(t, step)
	}

	ana := s.mustCreate("author", obj{"title": "Ana", "slug": "ana"}, nil)
	en := func(title string) map[string]obj {
		return map[string]obj{"en": {"title": title, "slug": strings.ToLower(title)}}
	}
	one := s.put("article", obj{"author": ana.GetId()}, en("One"))
	two := s.put("article", nil, en("Two"))
	three := s.put("article", nil, en("Three"))
	old := s.put("article", nil, en("Old"))
	s.unpublish(old)

	// The first read, one entry in each answer. A deletion before it is left
	// out, one during it is reported.
	f := a.feed(s.published, "article")
	changed, deleted, more := f.page(t, 1)
	if !more || len(deleted) != 0 || !slices.Equal(changed, []string{"One"}) {
		t.Errorf("the first page: %q %q %v", changed, deleted, more)
	}
	s.unpublish(s.get(one.GetId()))
	wantFeed("during the first read", f, []string{"Two", "Three"}, one.GetId())
	wantFeed("nothing new", f, nil)

	sr := a.feed("", "article", "locale", "sr")
	back := a.feed("", "article", "locale", "sr", "fallback", "default")
	wantFeed("sr", sr, nil)
	wantFeed("sr with fallback", back, []string{"Two", "Three"})

	// Publishing, also of a language.
	one = s.mustPublish(s.get(one.GetId()), "en")
	wantFeed("published again", f, []string{"One"})
	wantFeed("published again, fallback", back, []string{"One"})
	// Deleted can name an entry that the client does not have.
	wantFeed("published again, sr", sr, nil, one.GetId())
	saved := s.mustSave(s.writer, s.get(two.GetId()), nil, map[string]obj{"sr": {"title": "Dva", "slug": "dva"}})
	wantFeed("a draft", f, nil)
	two = s.mustPublish(saved, "sr")
	wantFeed("a new language", sr, []string{"Dva"})
	wantFeed("a new language, fallback", back, []string{"Dva"})
	wantFeed("a new language, en", f, []string{"Two"})
	two = s.unpublish(s.get(two.GetId()), "sr")
	wantFeed("a language is gone", sr, nil, two.GetId())
	wantFeed("a language is gone, fallback", back, []string{"Two"})
	wantFeed("a language is gone, en", f, []string{"Two"})

	// A relation shows only published entries, so the entries that link to a
	// target change with it.
	two = s.mustSave(s.writer, s.get(two.GetId()), nil, map[string]obj{"en": {"authors": []any{ana.GetId()}}})
	s.mustPublish(two, "en")
	linkers := s.put("article", obj{"content": []any{s.block("section", obj{
		"cards": []any{s.block("card", obj{"title": "c", "person": ana.GetId()})},
	})}}, en("Blocks"))
	plain := s.put("article", obj{"related": []any{three.GetId()}}, en("Related"))
	f.read(t)
	ana = s.mustPublish(s.get(ana.GetId()))
	wantFeed("the target is published", f, []string{"Blocks", "One", "Two"})
	s.mustPublish(s.get(ana.GetId()))
	wantFeed("the target is published again", f, nil)
	s.unpublish(s.get(ana.GetId()))
	wantFeed("the target is unpublished", f, []string{"Blocks", "One", "Two"})
	s.mustPublish(s.get(three.GetId()), "en")
	wantFeed("a target without a change", f, []string{"Three"})
	s.unpublish(s.get(three.GetId()))
	wantFeed("a linked target is unpublished", f, []string{"Related"}, three.GetId())
	s.mustPublish(s.get(three.GetId()), "en")
	wantFeed("a linked target is published", f, []string{"Related", "Three"})

	// Deleting.
	must(t, s.remove(s.editor, s.get(linkers.GetId())))
	must(t, s.remove(s.editor, s.get(plain.GetId())))
	wantFeed("deleted", f, nil, linkers.GetId(), plain.GetId())
	draft := s.mustCreate("article", nil, en("Draft"))
	must(t, s.remove(s.editor, draft))
	wantFeed("a deleted draft", f, nil)

	// Assets: each place that can have one.
	places := map[string]obj{
		"Cover":   {"cover": s.photo.GetId()},
		"Gallery": {"gallery": []any{s.photo.GetId()}},
		"Rich":    {"body": picture(s.photo.GetId())},
		"Block": {"content": []any{s.block("section", obj{
			"cards": []any{s.block("card", obj{"picture": s.photo.GetId()})},
		})}},
	}
	for title, values := range places {
		s.put("article", values, en(title))
	}
	s.mustCreate("article", obj{"cover": s.photo.GetId()}, en("Unpublished"))
	s.put("article", obj{"cover": s.clip.GetId()}, en("Clip"))
	f.read(t)
	with := []string{"Block", "Cover", "Gallery", "Rich"}
	update := func(req *cmsyv1.UpdateAssetRequest) {
		t.Helper()
		res, err := s.editor.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: s.photo.GetId()})
		must(t, err)
		req.Id, req.Revision = s.photo.GetId(), res.GetAsset().GetRevision()
		_, err = s.editor.assets.UpdateAsset(ctx, req)
		must(t, err)
	}
	update(&cmsyv1.UpdateAssetRequest{AltTexts: []*cmsyv1.AltText{{Locale: "en", Text: "New"}}})
	wantFeed("the alternative text", f, with)
	update(&cmsyv1.UpdateAssetRequest{Focus: &cmsyv1.FocusPoint{X: 0.1, Y: 0.2}})
	wantFeed("the focus point", f, with)
	name := "renamed.jpg"
	update(&cmsyv1.UpdateAssetRequest{FileName: &name})
	wantFeed("the file name", f, with)
	update(&cmsyv1.UpdateAssetRequest{FileName: &name})
	wantFeed("no change of the asset", f, nil)
	s.replace(t, s.photo.GetId())
	wantFeed("a new file", f, with)

	// A token works only with the same parameters.
	other := a.feed(s.published, "article", "locale", "sr")
	other.since = f.since
	if got := other.status(t); got != "invalid_parameter since" {
		t.Errorf("a token of other parameters: %s", got)
	}
	for _, params := range [][]string{{"richtext", "html"}, {"fields", "title"}, {"fallback", "default"}} {
		other = a.feed(s.published, "article", params...)
		other.since = f.since
		if got := other.status(t); got != "invalid_parameter since" {
			t.Errorf("a token of a request without %v: %s", params, got)
		}
	}
	other = a.feed("", "article")
	other.since = f.since
	if got := other.status(t); got != "invalid_parameter since" {
		t.Errorf("a token of a request with a token: %s", got)
	}
}

// replace sends a new file for an asset.
func (s *site) replace(t testing.TB, asset string) {
	t.Helper()
	res := s.editor.send(t, s.editor.tenant, asset, "new.jpg", strings.NewReader(string(testfiles.JPEG(t, 30, 30))))
	if res.status != 200 {
		t.Fatalf("replace: %d %v", res.status, res.answer)
	}
}

// A token of the feed stops working when the client must read all again.
func TestAPISyncExpired(t *testing.T) {
	s := newSite(t)
	a := s.app
	ctx := context.Background()
	en := func(title string) map[string]obj {
		return map[string]obj{"en": {"title": title, "slug": strings.ToLower(title)}}
	}
	s.put("article", nil, en("One"))
	two := s.put("article", nil, en("Two"))

	start := func() *feed {
		f := a.feed(s.published, "article")
		f.read(t)
		if got := f.status(t); got != "OK" {
			t.Fatalf("a new token: %s", got)
		}
		return f
	}
	expired := func(step string, f *feed) {
		t.Helper()
		res := a.apiGet(t, f.token, f.address(0))
		if got := problemCode(t, res); res.status != 410 || got != "sync_expired" {
			t.Errorf("%s: %d %s", step, res.status, got)
		}
	}

	f := start()
	s.alter("author", func(t *cmsyv1.ContentType) { t.Label = "Writers" })
	expired("a change of a type", f)
	f = start()
	_, err := s.editor.locales.AddLocale(ctx, &cmsyv1.AddLocaleRequest{Code: "de", Name: "Deutsch"})
	must(t, err)
	expired("a new language", f)
	f = start()
	_, err = s.editor.locales.SetDefaultLocale(ctx, &cmsyv1.SetDefaultLocaleRequest{Code: "sr"})
	must(t, err)
	expired("another default language", f)
	_, err = s.editor.locales.SetDefaultLocale(ctx, &cmsyv1.SetDefaultLocaleRequest{Code: "en"})
	must(t, err)
	f = start()
	doomed := s.makeType("doomed", textField("title")).GetId()
	expired("a new type "+doomed, f)
	f = start()
	s.alter("doomed", func(t *cmsyv1.ContentType) { t.Hidden = true })
	expired("a hidden type", f)

	// An old copy of the database: its numbers are smaller.
	f = start()
	a.owner(t, "UPDATE t_"+s.key()+".change_counter SET last = last - 1 RETURNING last::text")
	expired("an older database", f)
	a.owner(t, "UPDATE t_"+s.key()+".change_counter SET last = last + 1 RETURNING last::text")
	f = start()
	a.owner(t, "UPDATE t_"+s.key()+".change_counter SET feed_id = uuidv4() RETURNING last::text")
	expired("another feed", f)

	// The daily job forgets entries that are gone for 90 days.
	f = start()
	s.unpublish(s.get(two.GetId()))
	current := start()
	age := func(days int) {
		a.owner(t, "UPDATE t_"+s.key()+".changes SET changed_at = now() - make_interval(days => $1) RETURNING seq::text", days)
	}
	count := func() string {
		return a.owner(t, "SELECT count(*)::text FROM t_"+s.key()+".changes")[0]
	}
	age(89)
	a.runJob(t, "cmsy.daily")
	if got := count(); got != "2" {
		t.Errorf("rows after 89 days: %s", got)
	}
	if got := f.status(t); got != "OK" {
		t.Errorf("before the rows are gone: %s", got)
	}
	age(91)
	a.runJob(t, "cmsy.daily")
	// The row of the published entry stays.
	if got := count(); got != "1" {
		t.Errorf("rows after 91 days: %s", got)
	}
	expired("a deletion that is forgotten", f)
	if got := current.status(t); got != "OK" {
		t.Errorf("a token after the forgotten deletion: %s", got)
	}
}

// key is the key of the tenant of the test, which is in the names of its schema.
func (s *site) key() string {
	s.t.Helper()
	return s.app.strings(s.t, "SELECT key FROM platform.tenants WHERE slug = 'a'")[0]
}

// tolerated tells if an error is one that parallel work can give.
func tolerated(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeAborted, connect.CodeNotFound, connect.CodeFailedPrecondition, connect.CodeInvalidArgument:
		return true
	default:
		return false
	}
}

// Users publish, unpublish, delete and change files at the same time, and
// clients read the feed at any time. In the end each copy is equal to a full
// read.
func TestAPISyncParallel(t *testing.T) {
	s := newSite(t)
	a := s.app
	ctx := context.Background()

	var (
		mu       sync.Mutex
		articles []string
		authors  []string
	)
	for i := range 4 {
		authors = append(authors, s.mustCreate("author", obj{"title": "a" + strconv.Itoa(i), "slug": "a" + strconv.Itoa(i)}, nil).GetId())
	}
	pick := func(list *[]string) string {
		mu.Lock()
		defer mu.Unlock()
		if len(*list) == 0 {
			return ""
		}
		return (*list)[anyOf(len(*list))]
	}
	for i := range 8 {
		e := s.mustCreate("article", obj{"author": pick(&authors), "cover": s.photo.GetId()},
			map[string]obj{"en": {"title": "t" + strconv.Itoa(i), "slug": "t" + strconv.Itoa(i)}})
		articles = append(articles, e.GetId())
	}

	feeds := []*feed{
		a.feed(s.published, "article"),
		a.feed("", "article", "locale", "sr"),
		a.feed("", "article", "locale", "sr", "fallback", "default", "richtext", "html"),
		a.feed(s.published, "author"),
	}
	failed := func(step string, err error) {
		if err != nil && !tolerated(err) {
			t.Errorf("%s: %v", step, err)
		}
	}
	get := func(id string) *cmsyv1.Entry {
		res, err := s.editor.entries.GetEntry(ctx, &cmsyv1.GetEntryRequest{Entry: &cmsyv1.GetEntryRequest_Id{Id: id}})
		failed("get", err)
		return res.GetEntry()
	}
	locales := func() []string {
		return [][]string{{"en"}, {"sr"}, {"en", "sr"}}[anyOf(3)]
	}
	number := 100
	operate := func() {
		id := pick(&articles)
		if anyOf(4) == 0 {
			id = pick(&authors)
		}
		e := get(id)
		if e == nil {
			return
		}
		isArticle := e.GetTypeId() == s.types["article"].GetId()
		languages := locales()
		if !isArticle {
			languages = nil
		}
		switch anyOf(8) {
		case 0, 1:
			_, err := s.publish(s.editor, e, languages...)
			failed("publish", err)
		case 2:
			_, err := s.editor.entries.UnpublishEntry(ctx, &cmsyv1.UnpublishEntryRequest{
				Id: id, Revision: e.GetRevision(), Locales: languages,
			})
			failed("unpublish", err)
		case 3:
			failed("delete", s.remove(s.editor, e))
		case 4:
			if !isArticle {
				return
			}
			mu.Lock()
			number++
			n := strconv.Itoa(number)
			mu.Unlock()
			shared := obj{"author": pick(&authors), "related": []any{pick(&articles)}}
			res, err := s.writer.entries.SaveEntry(ctx, &cmsyv1.SaveEntryRequest{
				Id: id, Revision: e.GetRevision(),
				Changes: s.version("article", shared, map[string]obj{
					"en": {"title": "e" + n, "slug": "e" + n}, "sr": {"title": "s" + n, "slug": "s" + n},
				}),
			})
			failed("save", err)
			if err == nil {
				_, err = s.publish(s.editor, res.GetEntry(), locales()...)
				failed("publish", err)
			}
		case 5:
			mu.Lock()
			number++
			n := strconv.Itoa(number)
			mu.Unlock()
			res, err := s.writer.entries.CreateEntry(ctx, &cmsyv1.CreateEntryRequest{
				TypeId: s.types["article"].GetId(),
				Values: s.version("article", obj{"author": pick(&authors), "related": []any{pick(&articles)}},
					map[string]obj{"en": {"title": "c" + n, "slug": "c" + n}}),
			})
			failed("create", err)
			if err == nil {
				mu.Lock()
				articles = append(articles, res.GetEntry().GetId())
				mu.Unlock()
				_, err = s.publish(s.editor, res.GetEntry(), "en")
				failed("publish", err)
			}
		case 6:
			res, err := s.editor.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: s.photo.GetId()})
			failed("get the asset", err)
			_, err = s.editor.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
				Id: s.photo.GetId(), Revision: res.GetAsset().GetRevision(),
				Focus: &cmsyv1.FocusPoint{X: float64(anyOf(100)) / 100, Y: float64(anyOf(100)) / 100},
			})
			failed("change the asset", err)
		default:
			_, err := s.publish(s.editor, e, languages...)
			failed("publish", err)
		}
	}

	for round := range 6 {
		var workers, readers sync.WaitGroup
		for range 4 {
			workers.Go(func() {
				for range 15 {
					operate()
				}
			})
		}
		done := make(chan struct{})
		for _, f := range feeds {
			readers.Go(func() {
				for {
					select {
					case <-done:
						return
					default:
						f.page(t, 1+anyOf(5))
					}
				}
			})
		}
		workers.Wait()
		close(done)
		readers.Wait()
		for _, f := range feeds {
			f.read(t)
			f.same(t, "round "+strconv.Itoa(round))
		}
		if t.Failed() {
			return
		}
	}
	// A client that starts now has the same entries. The random work can have
	// removed all of them, so there is one more of each type.
	s.put("author", obj{"title": "last", "slug": "last"}, nil)
	s.put("article", nil, map[string]obj{"en": {"title": "last", "slug": "last"}})
	for _, f := range feeds {
		late := a.feed(f.token, strings.TrimPrefix(f.path, "/sync/"), f.params...)
		late.read(t)
		late.same(t, "a new client")
		if len(late.entries) == 0 && !slices.Contains(f.params, "sr") {
			t.Errorf("the feed %s %v is empty", f.path, f.params)
		}
	}
}

// Many entries are published at the same time while a client reads the feed. The
// client misses no entry and no new target of a relation.
func TestAPISyncLosesNothing(t *testing.T) {
	s := newSite(t)
	a := s.app
	const pairs = 30
	var work []*cmsyv1.Entry
	for i := range pairs {
		n := strconv.Itoa(i)
		author := s.mustCreate("author", obj{"title": n, "slug": n}, nil)
		article := s.mustCreate("article", obj{"author": author.GetId()}, map[string]obj{"en": {"title": n, "slug": n}})
		// The article is published alone first, so that only the change of its
		// target can give it a new number later.
		work = append(work, s.mustPublish(article, "en"), author)
	}
	// Pairs where neither is published yet.
	for i := range pairs {
		n := "n" + strconv.Itoa(i)
		author := s.mustCreate("author", obj{"title": n, "slug": n}, nil)
		work = append(work, s.mustCreate("article", obj{"author": author.GetId()},
			map[string]obj{"en": {"title": n, "slug": n}}), author)
	}
	f := a.feed(s.published, "article")
	f.read(t)

	done := make(chan struct{})
	var readers, writers sync.WaitGroup
	readers.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
				f.page(t, 3)
			}
		}
	})
	next := make(chan *cmsyv1.Entry)
	for range 8 {
		writers.Go(func() {
			for e := range next {
				locales := []string{}
				if e.GetTypeId() == s.types["article"].GetId() {
					locales = []string{"en"}
				}
				if _, err := s.publish(s.editor, e, locales...); err != nil {
					t.Error(err)
				}
			}
		})
	}
	// An article and its author at almost the same time.
	for i := 0; i < len(work); i += 2 {
		next <- work[i+1]
		next <- work[i]
	}
	close(next)
	writers.Wait()
	close(done)
	readers.Wait()

	f.read(t)
	f.same(t, "after the publishing")
	if len(f.entries) != 2*pairs {
		t.Errorf("the client has %d entries, want %d", len(f.entries), 2*pairs)
	}
	for id, text := range f.entries {
		if !strings.Contains(text, `"type":"author"`) {
			t.Errorf("the entry %s does not have its author: %.300s", id, text)
		}
	}
}

// An entry and the target of its relation are published at the same time, the
// entry gets its number first and a client reads before the target is
// committed. The entry must come again. So the entries that link to a target
// are found after the change counter is locked.
func TestAPISyncTargetAndLinker(t *testing.T) {
	s := newSite(t)
	a := s.app
	ctx := context.Background()
	author := s.mustCreate("author", obj{"title": "Ana", "slug": "ana"}, nil)
	article := s.mustCreate("article", obj{"author": author.GetId()},
		map[string]obj{"en": {"title": "t", "slug": "t"}})
	f := a.feed(s.published, "article")
	f.read(t)
	// The daily job of the start also locks the change counter. It must not be
	// one of the transactions that wait below.
	a.runJob(t, "cmsy.daily")

	// The number of the target takes some time, so that a client can read while
	// its transaction is open.
	schemaName := "t_" + s.key()
	conn, err := pgx.Connect(ctx, a.databaseURL)
	must(t, err)
	defer func() { must(t, conn.Close(ctx)) }()
	for _, statement := range []string{
		`CREATE FUNCTION ` + schemaName + `.slow() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN PERFORM pg_sleep(2); RETURN NEW; END $$`,
		`CREATE TRIGGER slow BEFORE INSERT ON ` + schemaName + `.changes FOR EACH ROW
			WHEN (NEW.doc_id = '` + author.GetId() + `') EXECUTE FUNCTION ` + schemaName + `.slow()`,
	} {
		_, err := conn.Exec(ctx, statement)
		must(t, err)
	}
	// Both transactions wait for the counter, the article first.
	tx, err := conn.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, "SELECT FROM "+schemaName+".change_counter FOR UPDATE")
	must(t, err)
	waiting := func(n int) {
		a.waitFor(t, strconv.Itoa(n)+" transactions wait", func() bool {
			return a.owner(t, `SELECT count(*)::text FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`)[0] == strconv.Itoa(n)
		})
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.publish(s.editor, article, "en")
		first <- err
	}()
	waiting(1)
	go func() {
		_, err := s.publish(s.editor, author)
		second <- err
	}()
	waiting(2)
	must(t, tx.Commit(ctx))

	must(t, <-first)
	f.read(t)
	if copied := f.entries[article.GetId()]; !strings.Contains(copied, `"author":null`) {
		t.Fatalf("the read was not before the target: %s", copied)
	}
	must(t, <-second)
	f.read(t)
	f.same(t, "after both")
}

// anyOf gives a random number from 0 to n-1.
func anyOf(n int) int { return rand.IntN(n) } //nolint:gosec // Test data, not a secret.

func TestAPISyncCache(t *testing.T) {
	s := newSite(t)
	a := s.app
	for token, want := range map[string]string{"": "public, no-cache", s.published: "private, no-cache"} {
		res := a.apiGet(t, token, "/sync/article")
		equal(t, "status", res.status, 200)
		// A cache that keeps an old answer would give an old position.
		equal(t, "Cache-Control", res.header.Get("Cache-Control"), want)
	}
}

// An entry gets the ID of a deleted entry of another type. A client of the first
// type must still see the deletion.
func TestAPISyncReusedID(t *testing.T) {
	s := newSite(t)
	a := s.app
	id := uuid.NewV7().String()
	create := func(typ string, shared obj, languages map[string]obj, locales ...string) *cmsyv1.Entry {
		t.Helper()
		res, err := s.writer.entries.CreateEntry(context.Background(), &cmsyv1.CreateEntryRequest{
			TypeId: s.types[typ].GetId(), Values: s.version(typ, shared, languages), Id: id,
		})
		must(t, err)
		return s.mustPublish(res.GetEntry(), locales...)
	}
	e := create("article", nil, map[string]obj{"en": {"title": "One", "slug": "one"}}, "en")
	f := a.feed(s.published, "article")
	f.read(t)
	must(t, s.remove(s.editor, e))
	create("author", obj{"title": "Ann", "slug": "ann"}, nil)

	_, deleted := f.read(t)
	equal(t, "deleted", deleted, []string{id})
	f.same(t, "after the ID is used again")
}

// The answers have addresses of files, so a new public address changes them.
func TestAPISyncNewAddress(t *testing.T) {
	s := newSite(t)
	a := s.app
	s.put("article", obj{"cover": s.photo.GetId()}, map[string]obj{"en": {"title": "One", "slug": "one"}})
	f := a.feed(s.published, "article")
	f.read(t)
	cfg := testConfig(a.databaseURL, testenv.VersityGW(t))
	cfg.PublicURL = &url.URL{Scheme: "https", Host: "new.example.com"}
	srv, err := New(t.Context(), cfg, "test")
	must(t, err)
	f.a = &app{server: srv, url: serve(t, srv), databaseURL: a.databaseURL, publicURL: cfg.PublicURL, logs: a.logs}
	equal(t, "after a new public address", f.status(t), "sync_expired")
}

// A schema that comes back from a backup has old numbers, which can be past the
// position of a client again.
func TestAPISyncRestore(t *testing.T) {
	s := newSite(t)
	a := s.app
	en := func(title string) map[string]obj {
		return map[string]obj{"en": {"title": title, "slug": strings.ToLower(title)}}
	}
	one := s.put("article", nil, en("One"))
	restore := testenv.BackupSchema(t, a.databaseURL, "t_"+s.key())

	// After the backup.
	e := s.mustSave(s.writer, s.get(one.GetId()), nil, en("Lost"))
	s.mustPublish(e, "en")
	f := a.feed(s.published, "article")
	f.read(t)

	restore()
	// The numbers are now past the position of the client again.
	s.put("article", nil, en("Two"))
	s.put("article", nil, en("Three"))
	equal(t, "after the restore", f.status(t), "sync_expired")
	f = a.feed(s.published, "article")
	f.read(t)
	f.same(t, "a new first read")
}
