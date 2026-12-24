//go:build integration

package server

import (
	"bufio"
	"io"
	"maps"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// largeSite has 10 entries with a body of 400 KB, and entries entries that each
// have all of them as related entries.
func largeSite(t *testing.T, entries int) (s *site, large []any) {
	t.Helper()
	s = newSite(t)
	text := strings.Repeat("word ", 400*1024/5)
	body := obj{"type": "doc", "content": []any{obj{"type": "paragraph", "content": []any{
		obj{"type": "text", "text": text},
	}}}}
	for i := range 10 {
		large = append(large, s.put("article", obj{"body": body},
			map[string]obj{"en": {"title": "large", "slug": "large-" + strconv.Itoa(i)}}).GetId())
	}
	for i := range entries {
		s.put("article", obj{"related": large},
			map[string]obj{"en": {"title": "small", "slug": "small-" + strconv.Itoa(i)}})
	}
	return s, large
}

func TestAPIAnswerSize(t *testing.T) {
	s, large := largeSite(t, 20)
	a := s.app
	// More large entries, without a link to another entry.
	body := a.read(t, "", "/content/article/"+large[0].(string)+"?richtext=json")["fields"].(obj)["body"]
	for i := range 20 {
		s.put("article", obj{"body": body},
			map[string]obj{"en": {"title": "large", "slug": "more-" + strconv.Itoa(i)}})
	}

	for _, path := range []string{
		"/content/article?limit=100&include=related",
		"/content/article?limit=100&richtext=both",
	} {
		res := a.apiGet(t, "", path)
		if got := problemCode(t, res); got != "answer_too_large" {
			t.Errorf("%s: %.200s, %d KB", path, got, len(res.body)>>10)
		}
	}
	for _, path := range []string{
		"/content/article?limit=100&richtext=both&fields=title",
		"/content/article?limit=10&richtext=both",
		"/content/article/" + large[0].(string) + "?richtext=both&include=related",
	} {
		if res := a.apiGet(t, "", path); res.status != http.StatusOK || len(res.body) > 20<<20 {
			t.Errorf("%s: %d, %d KB %.200s", path, res.status, len(res.body)>>10, res.body)
		}
	}

	// A page of the change feed ends early, and the client gets all entries.
	f := a.feed(s.published, "article", "richtext", "both")
	pages := 0
	for more := true; more; pages++ {
		res := a.apiGet(t, f.token, f.address(500))
		if res.status != http.StatusOK || len(res.body) > 20<<20 {
			t.Fatalf("sync: %d, %d KB %.200s", res.status, len(res.body)>>10, res.body)
		}
		_, _, more = f.page(t, 500)
		if pages > 10 {
			t.Fatal("the change feed does not end")
		}
	}
	if pages < 2 || len(f.entries) != 50 {
		t.Errorf("%d pages with %d entries, want 2 pages or more with 50", pages, len(f.entries))
	}
}

// Clients that ask for large answers and do not read them.
func TestAPISlowClients(t *testing.T) {
	s, _ := largeSite(t, 4)
	a := s.app
	// 4 entries with 10 included entries of 400 KB each: 16 MB.
	const path = "/api/v1/a/content/article?limit=4&include=related&fields=title,related&filter%5Btitle%5D%5Beq%5D=small"
	res := a.get(t, path)
	if res.status != http.StatusOK || len(res.body) < 15<<20 {
		t.Fatalf("GET %s: %d, %d KB", path, res.status, len(res.body)>>10)
	}
	runtime.GC()
	var before, now runtime.MemStats
	runtime.ReadMemStats(&before)
	peak := uint64(0)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapInuse)
			}
		}
	}()

	host := strings.TrimPrefix(a.url, "http://")
	var clients []net.Conn
	closeAll := func() {
		for _, c := range clients {
			_ = c.Close()
		}
	}
	defer closeAll()
	for range 25 {
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", host)
		must(t, err)
		clients = append(clients, conn)
		must(t, conn.(*net.TCPConn).SetReadBuffer(4<<10))
		_, err = io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: "+host+"\r\n\r\n")
		must(t, err)
	}
	// Each client reads only the status.
	statuses := map[int]int{}
	for _, c := range clients {
		must(t, c.SetReadDeadline(time.Now().Add(time.Minute)))
		// The body stays unread: closing it would read it.
		res, err := http.ReadResponse(bufio.NewReaderSize(c, 512), nil) //nolint:bodyclose // See above.
		must(t, err)
		statuses[res.StatusCode]++
		if res.StatusCode == http.StatusServiceUnavailable && res.Header.Get("Retry-After") == "" {
			t.Error("503 without Retry-After")
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&now)
	close(stop)
	<-done
	held := int64(now.HeapAlloc) - int64(before.HeapAlloc) //nolint:gosec // Far from the limit of int64.
	t.Logf("25 clients that do not read: statuses %v, heap before %d MB, held after GC %d MB, peak heap %d MB",
		statuses, before.HeapInuse>>20, held>>20, peak>>20)
	if held > 200<<20 {
		t.Errorf("the server holds %d MB for clients that do not read", held>>20)
	}
	if statuses[http.StatusOK] == 0 || statuses[http.StatusServiceUnavailable] == 0 {
		t.Errorf("statuses %v, want answers and refusals", statuses)
	}
	// The room comes back when the clients are gone.
	closeAll()
	a.waitFor(t, "an answer", func() bool { return a.get(t, path).status == http.StatusOK })
}

// The largest entry that can be saved can be read alone, and it is one page of
// the change feed.
func TestAPILargestEntry(t *testing.T) {
	s := newSite(t)
	a := s.app
	fields := []*cmsyv1.Field{textField("title"), slugField()}
	shared := obj{}
	// Each sign is 5 bytes in HTML.
	text := obj{"type": "doc", "content": []any{obj{"type": "paragraph", "content": []any{
		obj{"type": "text", "text": strings.Repeat("&", 480_000)},
	}}}}
	for i := range 8 {
		name := "body" + strconv.Itoa(i)
		fields = append(fields, richField(name))
		shared[name] = text
	}
	s.makeType("big", fields...)
	s.alter("big", publicType)
	var ids []string
	for i := range 2 {
		values := maps.Clone(shared)
		values["title"], values["slug"] = "big", "big-"+strconv.Itoa(i)
		ids = append(ids, s.put("big", values, nil).GetId())
	}

	res := a.apiGet(t, "", "/content/big/"+ids[0]+"?richtext=both")
	if res.status != http.StatusOK || len(res.body) < 21<<20 {
		t.Fatalf("the largest entry: %d, %d KB %.200s", res.status, len(res.body)>>10, res.body)
	}
	t.Logf("the largest entry is %d MB", len(res.body)>>20)
	if got := a.code(t, "", "/content/big?richtext=both"); got != "answer_too_large" {
		t.Errorf("a list: %s", got)
	}
	f := a.feed(s.published, "big", "richtext", "both")
	for i := range ids {
		_, _, more := f.page(t, 0)
		if len(f.entries) != i+1 || more != (i == 0) {
			t.Fatalf("page %d: %d entries, more is %v", i+1, len(f.entries), more)
		}
	}
}
