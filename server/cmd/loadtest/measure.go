// The measurements.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
)

// kind is one kind of request. do sends one and gives its time.
type kind struct {
	name string
	// limit is the largest p95, or noLimit.
	limit time.Duration
	// heavy requests have a fifth of the samples.
	heavy bool
	do    func(context.Context) (time.Duration, error)
}

func timed(fn func() error) (time.Duration, error) {
	start := time.Now()
	err := fn()
	return time.Since(start), err
}

// times are the measured times of one kind.
type times struct {
	mu     sync.Mutex
	all    []time.Duration
	errors int
	first  error
}

func (t *times) add(d time.Duration, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		t.errors++
		if t.first == nil {
			t.first = err
		}
		return
	}
	t.all = append(t.all, d)
}

// at gives the percentile p from 0 to 100.
func (t *times) at(p int) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.all) == 0 {
		return 0
	}
	slices.Sort(t.all)
	return t.all[max(0, (len(t.all)*p+99)/100-1)]
}

func ms(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f", float64(d)/float64(time.Millisecond))
}

// report collects what did not reach the goal.
type report struct{ failed []string }

func (r *report) fail(format string, args ...any) {
	r.failed = append(r.failed, fmt.Sprintf(format, args...))
}

func header(title string) {
	fmt.Printf("\n%s\n%-44s %6s %8s %8s %8s %8s %8s %6s %6s\n", title,
		"request (times in ms)", "count", "cold", "p50", "p95", "p99", "max", "errors", "limit")
}

// row prints the times of one kind. The limit is for its p95.
func (r *report) row(name string, t *times, cold, limit time.Duration) {
	p95 := t.at(95)
	shown := "-"
	if limit != noLimit {
		shown = fmt.Sprint(limit.Milliseconds())
	}
	fmt.Printf("%-44s %6d %8s %8s %8s %8s %8s %6d %6s\n", name, len(t.all), ms(cold), ms(t.at(50)), ms(p95),
		ms(t.at(99)), ms(t.at(100)), t.errors, shown)
	if t.errors > 0 {
		r.fail("%s: %d errors, the first one: %v", name, t.errors, t.first)
	}
	if limit != noLimit && p95 > limit {
		r.fail("%s: p95 is %s ms, the limit is %d ms", name, ms(p95), limit.Milliseconds())
	}
}

// site is what the measurements need to know.
type site struct {
	s    *state
	base string
	// api is the address of the content API.
	api string
	// users are the signed-in admins of the tenants.
	users []*user
}

func (m *site) content(t int, path string) string { return m.api + m.s.Tenants[t].Slug + path }

func (m *site) connect(ctx context.Context) error {
	address, err := m.s.Stack.address(ctx, "cmsy", "8080")
	if err != nil {
		return err
	}
	m.base = "http://" + address
	m.api = m.base + "/api/v1/"
	m.users = nil
	for _, t := range m.s.Tenants {
		m.users = append(m.users, &user{base: m.base, tenant: t.Slug, cookie: t.Cookie})
	}
	return nil
}

// page is an answer of a list or of the change feed of the content API.
type page struct {
	Data []struct {
		ID     string         `json:"id"`
		Fields map[string]any `json:"fields"`
	} `json:"data"`
	NextCursor *string `json:"next_cursor"`
	Next       string  `json:"next"`
	More       bool    `json:"more"`
}

func readPage(ctx context.Context, address string) (out page, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return out, err
	}
	res, err := web.Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		return out, fmt.Errorf("status %d: %s", res.StatusCode, body)
	}
	return out, json.NewDecoder(res.Body).Decode(&out)
}

// syncAll reads all entries of the type and gives the token.
func syncAll(ctx context.Context, address string) (count, pages int, token string, err error) {
	next := address + "?limit=500"
	for {
		p, err := readPage(ctx, next)
		if err != nil {
			return 0, 0, "", err
		}
		count, pages, token = count+len(p.Data), pages+1, p.Next
		if !p.More {
			return count, pages, token, nil
		}
		next = address + "?limit=500&since=" + p.Next
	}
}

// read is one request of the content API.
func (m *site) read(name string, limit time.Duration, address, etag string) kind {
	return kind{name: name, limit: limit, do: func(ctx context.Context) (time.Duration, error) {
		return timed(func() error {
			_, _, err := get(ctx, address, etag)
			return err
		})
	}}
}

// contentKinds are the requests of the content API of the first tenant.
func (m *site) contentKinds(ctx context.Context, o options) ([]kind, error) {
	articles := m.content(0, "/content/article")
	categories, err := readPage(ctx, m.content(0, "/content/category?limit=1"))
	if err != nil {
		return nil, err
	}
	category := categories.Data[0].ID

	// The cursor of the last page.
	var last, next string
	seen := 0
	for {
		address := articles + "?limit=100"
		if next != "" {
			address += "&cursor=" + next
		}
		p, err := readPage(ctx, address)
		if err != nil {
			return nil, err
		}
		seen += len(p.Data)
		if p.NextCursor == nil {
			break
		}
		last, next = next, *p.NextCursor
	}
	if seen != o.entries {
		return nil, fmt.Errorf("the list has %d articles and not %d: the data is wrong", seen, o.entries)
	}

	synced, pages, token, err := syncAll(ctx, m.content(0, "/sync/article"))
	if err != nil {
		return nil, err
	}
	if synced != o.entries {
		return nil, fmt.Errorf("the change feed has %d articles and not %d: the data is wrong", synced, o.entries)
	}
	first, err := readPage(ctx, articles+"?limit=20&include=category,authors")
	if err != nil {
		return nil, err
	}
	for _, field := range []string{"title", "slug", "body", "category", "authors", "cover", "blocks", "date"} {
		if first.Data[0].Fields[field] == nil {
			return nil, fmt.Errorf("an article has no %s: the data is wrong", field)
		}
	}
	etag, size, err := get(ctx, articles+"?limit=20", "")
	if err != nil {
		return nil, err
	}
	_, large, err := get(ctx, articles+"?limit=100&include=category,authors", "")
	if err != nil {
		return nil, err
	}
	log.Printf("a list of 20 articles has %d KB, one of 100 with include %d KB; a full read of the feed has %d pages",
		size>>10, large>>10, pages)

	one := func(name, query string) kind {
		return kind{name: name, do: func(ctx context.Context) (time.Duration, error) {
			address := articles + "/" + m.s.Sample[anyOf(len(m.s.Sample))] + query
			return timed(func() error {
				_, _, err := get(ctx, address, "")
				return err
			})
		}}
	}
	return []kind{
		m.read("list 20", goal, articles+"?limit=20", ""),
		m.read("list 100", longGoal, articles+"?limit=100", ""),
		m.read("list 20, sort title", goal, articles+"?sort=title", ""),
		m.read("list 20, sort -rating,title", goal, articles+"?sort=-rating,title", ""),
		m.read("list 20, filter rating>=90", goal, articles+"?filter[rating][gte]=90", ""),
		m.read("list 20, filter category, sort title", goal,
			articles+"?sort=title&filter[category][eq]="+category, ""),
		m.read("list 20, title contains (rare)", goal, articles+"?filter[title][contains]=777", ""),
		m.read("list 20, last page (cursor)", goal, articles+"?limit=20&cursor="+last, ""),
		m.read("list 20, locale sr", goal, articles+"?locale=sr", ""),
		m.read("list 20, include category,authors", goal, articles+"?include=category,authors", ""),
		m.read("list 20, blocks included, rich text as HTML", goal,
			articles+"?richtext=html&include=blocks.person,category", ""),
		m.read("list 100, include category,authors", longGoal, articles+"?limit=100&include=category,authors", ""),
		m.read("list 100, only title, slug and date", goal, articles+"?limit=100&fields=title,slug,date", ""),
		m.read("list 20 of pages (500)", goal, m.content(0, "/content/page"), ""),
		one("one entry", ""),
		one("one entry, include", "?include=category,authors,blocks.person&richtext=html"),
		m.read("list 20, 304 by ETag", goal, articles+"?limit=20", etag.Get("ETag")),
		{
			name: "sync, first page of 500", heavy: true,
			do: m.read("", noLimit, m.content(0, "/sync/article?limit=500"), "").do,
		},
		m.read("sync, no changes", noLimit, m.content(0, "/sync/article?since="+token), ""),
	}, nil
}

// adminKinds are the requests of the admin pages of the first tenant.
func (m *site) adminKinds(ctx context.Context) ([]kind, error) {
	first := m.s.Tenants[0]
	client := m.users[0].entries()
	typ := first.Types["article"]
	list := func(name string, req *cmsyv1.ListEntriesRequest) kind {
		req.TypeId = typ.ID
		return kind{name: name, limit: goal, do: func(ctx context.Context) (time.Duration, error) {
			return timed(func() error {
				res, err := client.ListEntries(ctx, req)
				if err == nil && len(res.GetEntries()) == 0 {
					return errors.New("the list is empty")
				}
				return err
			})
		}}
	}
	// The token of the last page.
	var last, next string
	for {
		res, err := client.ListEntries(ctx, &cmsyv1.ListEntriesRequest{TypeId: typ.ID, PageSize: 100, PageToken: next})
		if err != nil {
			return nil, err
		}
		if res.GetNextPageToken() == "" {
			break
		}
		last, next = next, res.GetNextPageToken()
	}
	var turn atomic.Int64
	entry := func() string { return first.Articles[int(turn.Add(1))%len(first.Articles)] }
	change := func(name string, publish bool) kind {
		return kind{name: name, do: func(ctx context.Context) (time.Duration, error) {
			id := entry()
			saved, took, err := save(ctx, client, typ, id)
			if err != nil || !publish {
				return took.save, err
			}
			return timed(func() error {
				_, err := client.PublishEntry(ctx, &cmsyv1.PublishEntryRequest{
					Id: id, Revision: saved.GetRevision(), Locales: locales,
				})
				return err
			})
		}}
	}
	return []kind{
		list("admin list", &cmsyv1.ListEntriesRequest{}),
		list("admin list 100", &cmsyv1.ListEntriesRequest{PageSize: 100}),
		list("admin list, sort title", &cmsyv1.ListEntriesRequest{Sort: cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC}),
		list("admin list, status published", &cmsyv1.ListEntriesRequest{
			Status: cmsyv1.EntryStatus_ENTRY_STATUS_PUBLISHED,
		}),
		list("admin list, locale sr", &cmsyv1.ListEntriesRequest{Locale: locales[1]}),
		list("admin list, last page", &cmsyv1.ListEntriesRequest{PageToken: last}),
		list("admin search (rare)", &cmsyv1.ListEntriesRequest{Search: "777"}),
		{name: "admin load entry", do: func(ctx context.Context) (time.Duration, error) {
			id := entry()
			return timed(func() error {
				_, err := client.GetEntry(ctx, &cmsyv1.GetEntryRequest{Entry: &cmsyv1.GetEntryRequest_Id{Id: id}})
				return err
			})
		}},
		change("admin save draft", false),
		change("admin publish", true),
	}, nil
}

type saveTimes struct{ load, save time.Duration }

// save changes one value of the draft of an article.
func save(
	ctx context.Context, client cmsyv1connect.EntryServiceClient, typ entryType, id string,
) (entry *cmsyv1.Entry, took saveTimes, err error) {
	var res *cmsyv1.GetEntryResponse
	took.load, err = timed(func() error {
		res, err = client.GetEntry(ctx, &cmsyv1.GetEntryRequest{Entry: &cmsyv1.GetEntryRequest_Id{Id: id}})
		return err
	})
	if err != nil {
		return nil, took, err
	}
	// The values of the other fields stay.
	shared, err := typ.byID(values{"rating": fmt.Sprint(anyOf(100))})
	if err != nil {
		return nil, took, err
	}
	took.save, err = timed(func() error {
		saved, err := client.SaveEntry(ctx, &cmsyv1.SaveEntryRequest{
			Id: id, Revision: res.GetEntry().GetRevision(), Changes: &cmsyv1.EntryVersion{Shared: shared},
		})
		entry = saved.GetEntry()
		return err
	})
	return entry, took, err
}

// closed sends the requests one after the other.
func (r *report) closed(ctx context.Context, o options, title string, kinds []kind, cold map[string]time.Duration) {
	header(title)
	for _, k := range kinds {
		var t times
		for range 5 {
			_, _ = k.do(ctx) // The warm-up.
		}
		n := o.samples
		if k.heavy {
			n /= 5
		}
		for range n {
			t.add(k.do(ctx))
		}
		r.row(k.name, &t, cold[k.name], k.limit)
	}
}

// load is a mix of requests over all tenants.
type load struct {
	m     *site
	etags []string
	since []string
	// writing lets one write of a tenant run at a time.
	writing []sync.Mutex
}

const (
	mixList    = "mixed: list 20"
	mixOne     = "mixed: one entry"
	mixSync    = "mixed: sync changes"
	mixETag    = "mixed: list 20 with ETag"
	mixLoad    = "mixed: admin load entry"
	mixSave    = "mixed: admin save draft"
	mixPublish = "mixed: admin publish"
)

var mixed = []string{mixList, mixOne, mixSync, mixETag, mixLoad, mixSave, mixPublish}

func (m *site) load(ctx context.Context) (*load, error) {
	n := len(m.s.Tenants)
	l := &load{m: m, etags: make([]string, n), since: make([]string, n), writing: make([]sync.Mutex, n)}
	return l, m.s.each(ctx, func(ctx context.Context, i int, _ *tenant) error {
		header, _, err := get(ctx, m.content(i, "/content/article"), "")
		if err != nil {
			return err
		}
		l.etags[i] = header.Get("ETag")
		// The first tenants have a long feed. Its token is at the end.
		_, _, l.since[i], err = syncAll(ctx, m.content(i, "/sync/article"))
		return err
	})
}

// result are the times of one run of the mix.
type result struct {
	kinds map[string]*times
	// reads are all requests of the content API.
	reads times
	rate  float64
}

// send sends one request or one write of the mix. at is when it had to start.
func (l *load) send(ctx context.Context, at time.Time, out *result) {
	i := anyOf(len(l.m.s.Tenants))
	t := l.m.s.Tenants[i]
	reading := func(name, address, etag string) {
		_, _, err := get(ctx, address, etag)
		d := time.Since(at)
		out.kinds[name].add(d, err)
		out.reads.add(d, err)
	}
	switch p := anyOf(100); {
	case p < 40:
		reading(mixList, l.m.content(i, "/content/article"), "")
	case p < 60:
		reading(mixOne, l.m.content(i, "/content/article/"+t.Articles[anyOf(len(t.Articles))]), "")
	case p < 75:
		reading(mixSync, l.m.content(i, "/sync/article?since="+l.since[i]), "")
	case p < 95 || !l.writing[i].TryLock():
		reading(mixETag, l.m.content(i, "/content/article"), l.etags[i])
	default:
		defer l.writing[i].Unlock()
		client := l.m.users[i].entries()
		id := t.Articles[anyOf(len(t.Articles))]
		wait := time.Since(at)
		saved, took, err := save(ctx, client, t.Types["article"], id)
		out.kinds[mixLoad].add(wait+took.load, err)
		if err != nil {
			return
		}
		out.kinds[mixSave].add(took.save, nil)
		out.kinds[mixPublish].add(timed(func() error {
			_, err := client.PublishEntry(ctx, &cmsyv1.PublishEntryRequest{
				Id: id, Revision: saved.GetRevision(), Locales: locales,
			})
			return err
		}))
	}
}

// open starts fn rate times each second, also if the earlier calls did not end,
// so that the waiting is a part of the times. It gives the reached rate.
func open(ctx context.Context, rate int, d time.Duration, fn func(at time.Time)) float64 {
	var group sync.WaitGroup
	start := time.Now()
	interval := time.Second / time.Duration(rate)
	count := int(d / interval)
	for i := range count {
		at := start.Add(time.Duration(i) * interval)
		time.Sleep(time.Until(at))
		if ctx.Err() != nil {
			break
		}
		group.Go(func() { fn(at) })
	}
	group.Wait()
	return float64(count) / max(time.Since(start), d).Seconds()
}

func (l *load) run(ctx context.Context, rate int, d time.Duration) *result {
	out := &result{kinds: map[string]*times{}}
	for _, name := range mixed {
		out.kinds[name] = &times{}
	}
	out.rate = open(ctx, rate, d, func(at time.Time) { l.send(ctx, at, out) })
	return out
}

func (r *report) mix(ctx context.Context, o options, l *load) {
	out := l.run(ctx, o.rate, 10*time.Second)
	header(fmt.Sprintf("Mixed load over all tenants, %d each second for 10 s (reached %.0f)", o.rate, out.rate))
	for _, name := range mixed {
		limit := noLimit
		if name == mixList || name == mixETag {
			limit = goal
		}
		r.row(name, out.kinds[name], 0, limit)
	}
}

// failures are the errors of all requests of a run, also of the writes.
func (r *result) failures() (count int, first error) {
	for _, name := range mixed {
		count += r.kinds[name].errors
		if first == nil {
			first = r.kinds[name].first
		}
	}
	return count, first
}

// used is the CPU time of this process.
func used() time.Duration {
	var u syscall.Rusage
	// It cannot fail for the own process.
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// highest raises the rate of the mix until the p95 of the reads is over the goal
// or a request fails.
func (r *report) highest(ctx context.Context, l *load) error {
	fmt.Printf("\nThe highest rate of the mix (95 %% reads) with a p95 of the reads up to %s\n", goal)
	fmt.Printf("%8s %8s %8s %8s %6s %18s %10s %10s\n",
		"rate/s", "reached", "p95 ms", "p99 ms", "errors", "load program CPU%", "cmsy CPU%", "db CPU%")
	best := 0
	for _, rate := range []int{100, 200, 300, 400, 600, 800, 1000, 1250, 1500, 2000, 2500, 3000} {
		var cpu [2]map[string]int64
		before, start := used(), time.Now()
		sample := func() (err error) {
			for i, service := range []string{"cmsy", "postgres"} {
				if cpu[i], err = l.m.s.Stack.cgroup(ctx, service, "cpu.stat"); err != nil {
					return err
				}
			}
			return nil
		}
		if err := sample(); err != nil {
			return err
		}
		first := [2]int64{cpu[0]["usage_usec"], cpu[1]["usage_usec"]}
		out := l.run(ctx, rate, 4*time.Second)
		if err := sample(); err != nil {
			return err
		}
		took := time.Since(start)
		share := func(i int) float64 {
			return float64(cpu[i]["usage_usec"]-first[i]) * 100 / float64(took.Microseconds())
		}
		p95 := out.reads.at(95)
		failed, cause := out.failures()
		fmt.Printf("%8d %8.0f %8s %8s %6d %18.0f %10.0f %10.0f\n", rate, out.rate, ms(p95), ms(out.reads.at(99)),
			failed, float64(used()-before)*100/float64(took), share(0), share(1))
		if failed > 0 {
			fmt.Printf("         the first error: %v\n", cause)
		}
		if p95 > goal || failed > 0 || out.rate < 0.95*float64(rate) {
			break
		}
		best = rate
	}
	fmt.Printf("highest rate inside the goal: %d requests each second\n", best)
	return nil
}

// slowly reads an answer with waits, as a client on a slow network.
func slowly(ctx context.Context, address string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	res, err := web.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	part := make([]byte, 64<<10)
	for {
		_, err := res.Body.Read(part)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// busy lets two tenants send heavy requests without a pause, and measures a
// third one.
func (r *report) busy(ctx context.Context, m *site) {
	const normal, length = 20, 8 * time.Second
	heavyContent := func(ctx context.Context, tenant, n int) error {
		if n%2 == 0 {
			return slowly(ctx, m.content(tenant, "/sync/article?limit=500"))
		}
		return slowly(ctx, m.content(tenant, "/content/article?limit=100&sort=title&include=category,authors"))
	}
	heavyAdmin := func(ctx context.Context, tenant, n int) error {
		req := &cmsyv1.ListEntriesRequest{
			TypeId: m.s.Tenants[tenant].Types["article"].ID, PageSize: 100,
			Sort: cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC,
		}
		if n%2 == 0 {
			req.Search = "no such title"
		}
		_, err := m.users[tenant].entries().ListEntries(ctx, req)
		return err
	}
	for _, step := range []struct {
		name  string
		heavy []func(context.Context, int, int) error
	}{
		{"content API", []func(context.Context, int, int) error{heavyContent}},
		{"content API and admin pages", []func(context.Context, int, int) error{heavyContent, heavyAdmin}},
	} {
		var done, refused atomic.Int64
		loaded, cancel := context.WithTimeout(ctx, length+time.Second)
		var group sync.WaitGroup
		for tenant := range 2 {
			for _, heavy := range step.heavy {
				for n := range 24 {
					group.Go(func() {
						for loaded.Err() == nil {
							err := heavy(loaded, tenant, n)
							switch {
							case err == nil:
								done.Add(1)
							case loaded.Err() == nil:
								refused.Add(1)
								// As the header Retry-After says.
								time.Sleep(time.Second)
							}
						}
					})
				}
			}
		}
		// The busy tenants take their places first.
		time.Sleep(time.Second)
		t := m.s.Tenants[normal]
		names := []string{"list 20", "one entry", "admin list", "admin load entry"}
		out := map[string]*times{}
		for _, name := range names {
			out[name] = &times{}
		}
		var turn atomic.Int64
		open(ctx, 40, length, func(at time.Time) {
			i := int(turn.Add(1))
			var err error
			switch i % 4 {
			case 0:
				_, _, err = get(ctx, m.content(normal, "/content/article"), "")
			case 1:
				_, _, err = get(ctx, m.content(normal, "/content/article/"+t.Articles[i%len(t.Articles)]), "")
			case 2:
				_, err = m.users[normal].entries().ListEntries(ctx,
					&cmsyv1.ListEntriesRequest{TypeId: t.Types["article"].ID})
			case 3:
				_, err = m.users[normal].entries().GetEntry(ctx, &cmsyv1.GetEntryRequest{Entry: &cmsyv1.GetEntryRequest_Id{Id: t.Articles[0]}})
			}
			out[names[i%4]].add(time.Since(at), err)
		})
		cancel()
		group.Wait()
		header(fmt.Sprintf("A normal tenant while two tenants are busy (%s): %d answers for them, %d refused",
			step.name, done.Load(), refused.Load()))
		for _, name := range names {
			r.row(name, out[name], 0, noLimit)
			if worst := out[name].at(100); worst > time.Second {
				r.fail("a normal tenant waited %s ms (%s, %s)", ms(worst), name, step.name)
			}
		}
	}
}

func measure(ctx context.Context, o options, s *state) error {
	m := &site{s: s}
	r := &report{}

	// Cold caches: Postgres and cmsy just started.
	took, err := s.Stack.restart(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("\nstart of cmsy with %d tenants, after a restart of Postgres: %s ms\n", len(s.Tenants), ms(took))
	if err := m.connect(ctx); err != nil {
		return err
	}
	var every times
	for i := range s.Tenants {
		every.add(timed(func() error {
			_, _, err := get(ctx, m.content(i, "/content/article"), "")
			return err
		}))
	}
	header("Cold caches: the first request of each tenant")
	r.row("list 20", &every, 0, goal)

	content, err := m.contentKinds(ctx, o)
	if err != nil {
		return err
	}
	admin, err := m.adminKinds(ctx)
	if err != nil {
		return err
	}
	// The first request of each kind, after one more restart. A restart keeps
	// the addresses, which the kinds have.
	if _, err := s.Stack.restart(ctx); err != nil {
		return err
	}
	if err := m.connect(ctx); err != nil {
		return err
	}
	cold := map[string]time.Duration{}
	for _, k := range slices.Concat(content, admin) {
		if cold[k.name], err = k.do(ctx); err != nil {
			return fmt.Errorf("%s: %w", k.name, err)
		}
	}

	r.closed(ctx, o, "Content API, one request at a time (tenant with the large type)", content, cold)
	start := time.Now()
	count, pages, token, err := syncAll(ctx, m.content(0, "/sync/article"))
	if err != nil {
		return err
	}
	fmt.Printf("full read of the feed: %d entries, %d pages, %s ms\n", count, pages, ms(time.Since(start)))
	publish := admin[len(admin)-1]
	for range 20 {
		if _, err := publish.do(ctx); err != nil {
			return err
		}
	}
	r.closed(ctx, o, "Change feed after 20 publications",
		[]kind{m.read("sync, 20 changes", noLimit, m.content(0, "/sync/article?since="+token), "")}, nil)
	r.closed(ctx, o, "Admin pages (RPC), one request at a time", admin, cold)

	l, err := m.load(ctx)
	if err != nil {
		return err
	}
	r.mix(ctx, o, l)
	if err := r.highest(ctx, l); err != nil {
		return err
	}
	r.busy(ctx, m)
	if err := s.size(ctx); err != nil {
		return err
	}
	if len(r.failed) > 0 {
		return fmt.Errorf("the goal is not reached:\n  %s", strings.Join(r.failed, "\n  "))
	}
	fmt.Printf("\nThe goal is reached: each list request has a p95 within its limit: %s, and %s for 100 "+
		"entries with the full text.\n", goal, longGoal)
	return ctx.Err()
}

// size prints the CPU use without requests, the memory of the containers and
// the size of the database.
func (s *state) size(ctx context.Context) error {
	// The work after the last requests ends first.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	idle, err := s.Stack.idle(ctx, 10*time.Second)
	if err != nil {
		return err
	}
	fmt.Printf("\nCPU without requests, in %% of one CPU: cmsy %.1f, postgres %.1f, s3 %.1f\n",
		idle["cmsy"], idle["postgres"], idle["s3"])
	memory := map[string]int64{}
	for _, service := range services {
		n, err := s.Stack.memory(ctx, service)
		if err != nil {
			return err
		}
		memory[service] = n
	}
	conn, err := s.Stack.superuser(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var tables, indexes, size int64
	err = conn.QueryRow(ctx, `SELECT count(*) FILTER (WHERE relkind = 'r'), count(*) FILTER (WHERE relkind = 'i'),
		pg_database_size(current_database()) FROM pg_class`).Scan(&tables, &indexes, &size)
	if err != nil {
		return err
	}
	fmt.Printf("\nmemory: cmsy %d MB, postgres %d MB, s3 %d MB\n", memory["cmsy"], memory["postgres"], memory["s3"])
	fmt.Printf("database: %d MB, %d tables, %d indexes\n", size>>20, tables, indexes)
	return nil
}
