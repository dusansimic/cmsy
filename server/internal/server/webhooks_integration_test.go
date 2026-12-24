//go:build integration

// The webhooks: events, signatures, repeats and limits. All receivers run on
// this computer.
package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/testenv"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

const (
	published     = cmsyv1.WebhookEvent_WEBHOOK_EVENT_ENTRY_PUBLISHED
	unpublished   = cmsyv1.WebhookEvent_WEBHOOK_EVENT_ENTRY_UNPUBLISHED
	deletedEvent  = cmsyv1.WebhookEvent_WEBHOOK_EVENT_ENTRY_DELETED
	assetChanged  = cmsyv1.WebhookEvent_WEBHOOK_EVENT_ASSET_CHANGED
	schemaChange  = cmsyv1.WebhookEvent_WEBHOOK_EVENT_SCHEMA_CHANGED
	waitingStatus = cmsyv1.DeliveryStatus_DELIVERY_STATUS_WAITING
	sentStatus    = cmsyv1.DeliveryStatus_DELIVERY_STATUS_SENT
	failedStatus  = cmsyv1.DeliveryStatus_DELIVERY_STATUS_FAILED
)

var allEvents = []cmsyv1.WebhookEvent{published, unpublished, deletedEvent, assetChanged, schemaChange}

func allowPrivate(c *config.Config) { c.WebhookAllowPrivate = true }

func (b *browser) webhooks() cmsyv1connect.WebhookServiceClient {
	return cmsyv1connect.NewWebhookServiceClient(b.rpc)
}

// hookRequest is one request that a receiver got.
type hookRequest struct {
	path   string
	header http.Header
	body   []byte
}

type hookBody struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      struct {
		Tenant string `json:"tenant"`
		Events []struct {
			Type  string    `json:"type"`
			At    time.Time `json:"at"`
			Entry *struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"entry"`
			Asset *struct {
				ID string `json:"id"`
			} `json:"asset"`
			Locales []string `json:"locales"`
		} `json:"events"`
		Truncated bool `json:"truncated"`
	} `json:"data"`
}

func (r hookRequest) read(t testing.TB) hookBody {
	t.Helper()
	var body hookBody
	must(t, json.Unmarshal(r.body, &body))
	return body
}

// events gives each event of the request as "type entry-or-asset languages".
func (r hookRequest) events(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, e := range r.read(t).Data.Events {
		parts := []string{e.Type}
		if e.Entry != nil {
			parts = append(parts, e.Entry.Type, e.Entry.ID)
		}
		if e.Asset != nil {
			parts = append(parts, e.Asset.ID)
		}
		if e.Locales != nil {
			parts = append(parts, "["+strings.Join(e.Locales, " ")+"]")
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

// signedBy checks the signatures as a receiver does: one for each secret, in
// this order.
func (r hookRequest) signedBy(t testing.TB, secrets ...string) {
	t.Helper()
	id, timestamp := r.header.Get("Webhook-Id"), r.header.Get("Webhook-Timestamp")
	var want []string
	for _, secret := range secrets {
		text, ok := strings.CutPrefix(secret, "whsec_")
		if !ok {
			t.Fatal("the secret has no prefix")
		}
		key, err := base64.StdEncoding.DecodeString(text)
		must(t, err)
		if len(key) < 24 || len(key) > 64 {
			t.Errorf("the key has %d bytes", len(key))
		}
		mac := hmac.New(sha256.New, key)
		_, err = mac.Write([]byte(id + "." + timestamp + "." + string(r.body)))
		must(t, err)
		want = append(want, "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}
	if got := r.header.Get("Webhook-Signature"); got != strings.Join(want, " ") {
		t.Errorf("signature %q, want %q", got, strings.Join(want, " "))
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	must(t, err)
	if age := time.Since(time.Unix(seconds, 0)); age < -time.Minute || age > time.Minute {
		t.Errorf("the timestamp is %v old", age)
	}
}

// receiver is a webhook receiver on this computer.
type receiver struct {
	url string

	mu       sync.Mutex
	requests []hookRequest
	// status is the answer. header is added to it.
	status int
	header http.Header
	// hold keeps requests open until it is closed.
	hold          chan struct{}
	running, most int
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	rc := &receiver{status: http.StatusNoContent}
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		rc.mu.Lock()
		rc.requests = append(rc.requests, hookRequest{path: r.URL.Path, header: r.Header.Clone(), body: body})
		rc.running++
		rc.most = max(rc.most, rc.running)
		hold := rc.hold
		rc.mu.Unlock()
		defer func() {
			rc.mu.Lock()
			defer rc.mu.Unlock()
			rc.running--
		}()
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			case <-stop:
				return
			}
		}
		rc.mu.Lock()
		status, header := rc.status, rc.header
		rc.mu.Unlock()
		for name, values := range header {
			w.Header()[name] = values
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(func() {
		close(stop)
		srv.Close()
	})
	rc.url = srv.URL
	return rc
}

func (rc *receiver) answer(status int, header ...string) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.status, rc.header = status, http.Header{}
	for i := 0; i+1 < len(header); i += 2 {
		rc.header.Set(header[i], header[i+1])
	}
}

// block holds the next requests until release is called.
func (rc *receiver) block() (release func()) {
	hold := make(chan struct{})
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.hold = hold
	return func() {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		rc.hold = nil
		close(hold)
	}
}

func (rc *receiver) got() []hookRequest {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return slices.Clone(rc.requests)
}

func (rc *receiver) state() (running, most int) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.running, rc.most
}

// wait waits for n requests in total and returns them.
func (rc *receiver) wait(t testing.TB, a *app, n int) []hookRequest {
	t.Helper()
	a.waitFor(t, strconv.Itoa(n)+" requests", func() bool { return len(rc.got()) >= n })
	return rc.got()
}

type hook struct {
	*cmsyv1.Webhook
	secret string
}

func addHook(
	t testing.TB, admin *browser, address string, collect int32, events ...cmsyv1.WebhookEvent,
) hook {
	t.Helper()
	res, err := admin.webhooks().CreateWebhook(context.Background(), &cmsyv1.CreateWebhookRequest{
		Settings: &cmsyv1.WebhookSettings{
			Name: "Site", Url: address, Events: events, CollectSeconds: collect, Enabled: true,
		},
	})
	must(t, err)
	return hook{res.GetWebhook(), res.GetSecret()}
}

func updateHook(t testing.TB, admin *browser, h hook, change func(*cmsyv1.WebhookSettings)) *cmsyv1.Webhook {
	t.Helper()
	settings := h.GetSettings()
	change(settings)
	res, err := admin.webhooks().UpdateWebhook(context.Background(), &cmsyv1.UpdateWebhookRequest{
		Id: h.GetId(), Settings: settings,
	})
	must(t, err)
	return res.GetWebhook()
}

func sendTest(t testing.TB, admin *browser, h hook) string {
	t.Helper()
	res, err := admin.webhooks().SendTestWebhook(context.Background(), &cmsyv1.SendTestWebhookRequest{Id: h.GetId()})
	must(t, err)
	return res.GetDeliveryId()
}

func deliveries(t testing.TB, admin *browser, h hook) []*cmsyv1.Delivery {
	t.Helper()
	res, err := admin.webhooks().ListDeliveries(context.Background(), &cmsyv1.ListDeliveriesRequest{
		WebhookId: h.GetId(), PageSize: 100,
	})
	must(t, err)
	return res.GetDeliveries()
}

func sendAgain(admin *browser, id string) error {
	_, err := admin.webhooks().SendAgain(context.Background(), &cmsyv1.SendAgainRequest{DeliveryId: id})
	return err
}

func findHook(t testing.TB, admin *browser, id string) *cmsyv1.Webhook {
	t.Helper()
	res, err := admin.webhooks().ListWebhooks(context.Background(), &cmsyv1.ListWebhooksRequest{})
	must(t, err)
	for _, w := range res.GetWebhooks() {
		if w.GetId() == id {
			return w
		}
	}
	t.Fatalf("there is no webhook %s", id)
	return nil
}

// waitDelivery waits until the delivery matches.
func waitDelivery(
	t testing.TB, a *app, admin *browser, h hook, id, what string, match func(*cmsyv1.Delivery) bool,
) *cmsyv1.Delivery {
	t.Helper()
	var found *cmsyv1.Delivery
	a.waitFor(t, what, func() bool {
		for _, d := range deliveries(t, admin, h) {
			if d.GetId() == id && match(d) {
				found = d
				return true
			}
		}
		return false
	})
	return found
}

func has(status cmsyv1.DeliveryStatus) func(*cmsyv1.Delivery) bool {
	return func(d *cmsyv1.Delivery) bool { return d.GetStatus() == status }
}

// settle waits until no delivery waits or collects.
func settle(t testing.TB, a *app) {
	t.Helper()
	a.waitFor(t, "all deliveries are done", func() bool {
		return len(a.strings(t, `SELECT id::text FROM platform.webhook_deliveries
			WHERE status IN ('collecting', 'waiting') UNION ALL SELECT id::text FROM platform.webhook_events`)) == 0
	})
}

// hurry makes the waiting deliveries due now, except those of the webhook keep.
// No request must be blocked.
func hurry(t testing.TB, a *app, keep ...hook) {
	t.Helper()
	// A request that runs now would write its own time again.
	a.waitFor(t, "no request runs", func() bool {
		return len(a.strings(t, "SELECT id::text FROM platform.webhook_deliveries WHERE claimed_until > now()")) == 0
	})
	except := uuid.Nil()
	for _, h := range keep {
		except = uuid.MustParse(h.GetId())
	}
	a.sql(t, func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `UPDATE platform.webhook_deliveries SET next_attempt_at = now()
			WHERE status IN ('collecting', 'waiting') AND webhook_id <> $1`, except)
		return err
	})
}

// noErrors checks the log. A line with expected is not an error of the test.
func noErrors(t *testing.T, a *app, expected ...string) {
	t.Helper()
	for line := range strings.Lines(a.logs.String()) {
		if strings.Contains(line, "level=ERROR") &&
			!slices.ContainsFunc(expected, func(e string) bool { return strings.Contains(line, e) }) {
			t.Errorf("an error is in the log: %s", line)
		}
	}
}

// hooksCMS is a CMS with the type "product" that has a title and a picture.
func hooksCMS(t *testing.T) *cms {
	t.Helper()
	c := newCMS(t, allowPrivate)
	c.makeType("product", textField("title", translated), mediaField("photo", false))
	return c
}

func (c *cms) product(title string, shared obj) *cmsyv1.Entry {
	c.t.Helper()
	return c.mustCreate("product", shared, map[string]obj{"en": {"title": title}, "sr": {"title": title + " sr"}})
}

func TestWebhookEvents(t *testing.T) {
	ctx := context.Background()
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	rc := newReceiver(t)

	// Without a webhook there are no rows.
	first := c.mustPublish(c.product("first", nil), "en")
	equal(t, "deliveries without a webhook", a.strings(t, "SELECT id::text FROM platform.webhook_deliveries"), []string{})

	h := addHook(t, admin, rc.url+"/hook", 0, allEvents...)
	next := 0
	// expect waits for one more request and checks its events.
	expect := func(step string, events ...string) hookRequest {
		t.Helper()
		next++
		r := rc.wait(t, a, next)[next-1]
		equal(t, step, r.events(t), events)
		return r
	}

	e := c.mustPublish(c.product("bread", nil), "sr", "en")
	r := expect("publish", "entry.published product "+e.GetId()+" [en sr]")
	r.signedBy(t, h.secret)
	body := r.read(t)
	equal(t, "type", body.Type, "content.changed")
	equal(t, "tenant", body.Data.Tenant, "a")
	equal(t, "truncated", body.Data.Truncated, false)
	if age := time.Since(body.Timestamp); age < 0 || age > time.Minute {
		t.Errorf("timestamp %v", body.Timestamp)
	}
	equal(t, "path", r.path, "/hook")
	equal(t, "content type", r.header.Get("Content-Type"), "application/json")
	equal(t, "user agent", r.header.Get("User-Agent"), "cmsy-webhooks")
	for _, secret := range []string{"bread", "Person", "@example.com"} {
		if strings.Contains(string(r.body), secret) {
			t.Errorf("the body has %q: %s", secret, r.body)
		}
	}
	d := waitDelivery(t, a, admin, h, r.header.Get("Webhook-Id"), "sent", has(sentStatus))
	equal(t, "body of the delivery", d.GetBody(), string(r.body))
	equal(t, "events of the delivery", d.GetEvents(), []cmsyv1.WebhookEvent{published})
	equal(t, "count", d.GetEventCount(), int32(1))
	equal(t, "attempts", d.GetAttempts(), int32(1))
	equal(t, "response", d.GetResponseStatus(), int32(204))
	equal(t, "no next attempt", d.GetNextAttemptAt() == nil, true)

	e = c.unpublish(e, "sr")
	expect("unpublish one language", "entry.unpublished product "+e.GetId()+" [sr]")
	must(t, c.remove(c.editor, c.get(e.GetId())))
	expect("delete a published entry", "entry.deleted product "+e.GetId()+" [en]")
	// An entry that was never published: no event.
	must(t, c.remove(c.writer, c.product("draft", nil)))

	// A transaction that does not commit leaves no event.
	c.app.owner(t, `CREATE FUNCTION platform.refuse() RETURNS trigger LANGUAGE plpgsql
		AS 'BEGIN RAISE EXCEPTION ''refused''; END'`)
	c.app.owner(t, `CREATE CONSTRAINT TRIGGER refuse AFTER INSERT ON platform.audit_log DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW WHEN (NEW.action = 'entry.published') EXECUTE FUNCTION platform.refuse()`)
	count := func() []string {
		return a.strings(t, `SELECT (SELECT count(*) FROM platform.webhook_deliveries)::text || ' ' ||
			(SELECT count(*) FROM platform.webhook_events)::text`)
	}
	before := count()
	if _, err := c.publish(c.editor, c.product("rolled back", nil), "en"); err == nil {
		t.Fatal("the publishing did not fail")
	}
	equal(t, "rows after a rollback", count(), before)
	c.app.owner(t, "DROP TRIGGER refuse ON platform.audit_log")

	// Assets: only a change of one that a published entry uses.
	photo := c.writer.upload(t, "photo.png", testfiles.PNG(t, testfiles.Noise(40, 30)))
	update := func(step string, change func(*cmsyv1.UpdateAssetRequest)) {
		t.Helper()
		got, err := c.editor.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: photo.GetId()})
		must(t, err)
		req := &cmsyv1.UpdateAssetRequest{Id: photo.GetId(), Revision: got.GetAsset().GetRevision()}
		change(req)
		if _, err := c.editor.assets.UpdateAsset(ctx, req); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	text := func(value string) func(*cmsyv1.UpdateAssetRequest) {
		return func(r *cmsyv1.UpdateAssetRequest) {
			r.AltTexts = []*cmsyv1.AltText{{Locale: "en", Text: value}}
		}
	}
	update("unused asset", text("A loaf"))
	draft := c.product("with photo", obj{"photo": photo.GetId()})
	update("asset of a draft", text("A bread"))
	c.mustPublish(draft, "en")
	expect("publish with a photo", "entry.published product "+draft.GetId()+" [en]")

	change := "asset.changed " + photo.GetId()
	update("alternative text", text("A rye bread"))
	expect("alternative text", change)
	focus := func(r *cmsyv1.UpdateAssetRequest) { r.Focus = &cmsyv1.FocusPoint{X: 0.25, Y: 0.75} }
	update("focus", focus)
	expect("focus point", change)
	name := func(r *cmsyv1.UpdateAssetRequest) { r.FileName = new("bread.png") }
	update("name", name)
	expect("file name", change)
	// The same values again: no event.
	update("same text", text("A rye bread"))
	update("same focus", focus)
	update("same name", name)
	res := c.editor.send(t, "a", photo.GetId(), "new.png", strings.NewReader(string(
		testfiles.PNG(t, testfiles.Noise(30, 20)))))
	equal(t, "replace", res.status, http.StatusOK)
	expect("new file", change)

	// A change of the types or the languages.
	c.alter("product", func(typ *cmsyv1.ContentType) { typ.Label = "Products" })
	expect("content type", "schema.changed")
	_, err := c.editor.locales.AddLocale(ctx, &cmsyv1.AddLocaleRequest{Code: "de", Name: "Deutsch"})
	must(t, err)
	r = expect("language", "schema.changed")
	equal(t, "no more data", strings.Count(string(r.body), `"at":`), 1)

	settle(t, a)
	equal(t, "no other request", len(rc.got()), next)
	list := deliveries(t, admin, h)
	equal(t, "deliveries", len(list), next)
	for i := 1; i < len(list); i++ {
		if list[i-1].GetCreatedAt().AsTime().Before(list[i].GetCreatedAt().AsTime()) {
			t.Error("the list does not have the newest first")
		}
	}
	// The pages.
	page, err := admin.webhooks().ListDeliveries(ctx, &cmsyv1.ListDeliveriesRequest{
		WebhookId: h.GetId(), PageSize: 4,
	})
	must(t, err)
	second, err := admin.webhooks().ListDeliveries(ctx, &cmsyv1.ListDeliveriesRequest{
		WebhookId: h.GetId(), PageSize: 4, PageToken: page.GetNextPageToken(),
	})
	must(t, err)
	equal(t, "second page", second.GetDeliveries()[0].GetId(), list[4].GetId())
	if first.GetId() == "" {
		t.Error("no entry")
	}

	// Only the events that the webhook wants.
	other := newReceiver(t)
	addHook(t, admin, other.url, 0, deletedEvent)
	gone := c.mustPublish(c.product("gone", nil), "en")
	must(t, c.remove(c.editor, c.get(gone.GetId())))
	equal(t, "only deletions", other.wait(t, a, 1)[0].events(t),
		[]string{"entry.deleted product " + gone.GetId() + " [en]"})
	settle(t, a)
	equal(t, "only deletions", len(other.got()), 1)
	noErrors(t, a, "refused (SQLSTATE P0001)")
}

func TestWebhookRepeats(t *testing.T) {
	ctx := context.Background()
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	rc := newReceiver(t)
	rc.answer(http.StatusInternalServerError)
	h := addHook(t, admin, rc.url+"/s3cr3t-path?key=s3cr3t-key", 0, published)

	c.mustPublish(c.product("bread", nil), "en")
	first := rc.wait(t, a, 1)[0]
	id := first.header.Get("Webhook-Id")
	// The first repeat comes by itself after 5 seconds.
	second := rc.wait(t, a, 2)[1]
	equal(t, "same ID", second.header.Get("Webhook-Id"), id)
	equal(t, "same body", string(second.body), string(first.body))
	if second.header.Get("Webhook-Timestamp") == first.header.Get("Webhook-Timestamp") {
		t.Error("the timestamp is of the first attempt")
	}
	second.signedBy(t, h.secret)

	delays := []time.Duration{
		5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour,
		5 * time.Hour, 10 * time.Hour, 14 * time.Hour, 20 * time.Hour,
	}
	for attempt := 2; attempt <= 9; attempt++ {
		if attempt > 2 {
			hurry(t, a)
		}
		d := waitDelivery(t, a, admin, h, id, "attempt "+strconv.Itoa(attempt), func(d *cmsyv1.Delivery) bool {
			return d.GetAttempts() == int32(attempt) //nolint:gosec // At most 9.
		})
		equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_STATUS)
		equal(t, "status code", d.GetResponseStatus(), int32(500))
		if attempt == 9 {
			equal(t, "status after the last attempt", d.GetStatus(), failedStatus)
			break
		}
		equal(t, "status", d.GetStatus(), waitingStatus)
		wait := d.GetNextAttemptAt().AsTime().Sub(d.GetLastAttemptAt().AsTime())
		if base := delays[attempt-1]; wait < base || wait > base+base/10 {
			t.Errorf("wait after attempt %d: %v, want %v", attempt, wait, base)
		}
		wantCode(t, "send a waiting delivery again", sendAgain(admin, id), connect.CodeFailedPrecondition)
	}
	equal(t, "requests", len(rc.got()), 9)
	equal(t, "last status", findHook(t, admin, h.GetId()).GetLastStatus(), failedStatus)

	// Send again: the same ID and body, and the attempts from the beginning.
	rc.answer(http.StatusTooManyRequests, "Retry-After", "3600")
	must(t, sendAgain(admin, id))
	again := rc.wait(t, a, 10)[9]
	equal(t, "same ID", again.header.Get("Webhook-Id"), id)
	equal(t, "same body", string(again.body), string(first.body))
	d := waitDelivery(t, a, admin, h, id, "asked to wait", func(d *cmsyv1.Delivery) bool {
		return d.GetAttempts() == 1
	})
	if wait := d.GetNextAttemptAt().AsTime().Sub(d.GetLastAttemptAt().AsTime()); wait != time.Hour {
		t.Errorf("wait with Retry-After: %v", wait)
	}
	rc.answer(http.StatusOK)
	hurry(t, a)
	d = waitDelivery(t, a, admin, h, id, "sent", has(sentStatus))
	equal(t, "attempts", d.GetAttempts(), int32(2))
	equal(t, "no problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_UNSPECIFIED)
	equal(t, "last status", findHook(t, admin, h.GetId()).GetLastStatus(), sentStatus)

	// A redirect is not followed.
	target := newReceiver(t)
	rc.answer(http.StatusFound, "Location", target.url)
	test := sendTest(t, admin, h)
	d = waitDelivery(t, a, admin, h, test, "redirect", has(failedStatus))
	equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_STATUS)
	equal(t, "status code", d.GetResponseStatus(), int32(302))
	equal(t, "a test is not repeated", d.GetAttempts(), int32(1))
	equal(t, "requests after the redirect", len(target.got()), 0)

	// The new secret signs with the old one for 24 hours.
	rc.answer(http.StatusOK)
	res, err := admin.webhooks().ReplaceWebhookSecret(ctx, &cmsyv1.ReplaceWebhookSecretRequest{Id: h.GetId()})
	must(t, err)
	if res.GetSecret() == h.secret {
		t.Error("the secret did not change")
	}
	seen := len(rc.got())
	sendTest(t, admin, h)
	r := rc.wait(t, a, seen+1)[seen]
	r.signedBy(t, res.GetSecret(), h.secret)
	equal(t, "test", r.read(t).Type, "webhook.test")
	equal(t, "test events", len(r.read(t).Data.Events), 0)
	a.exec(t, "UPDATE platform.webhooks SET old_secret_until = now() - interval '1 second'")
	sendTest(t, admin, h)
	rc.wait(t, a, seen+2)[seen+1].signedBy(t, res.GetSecret())

	// The address and the secrets are in no log and no audit event.
	settle(t, a)
	for _, secret := range []string{"s3cr3t", h.secret, res.GetSecret(), strings.TrimPrefix(h.secret, "whsec_")} {
		if strings.Contains(a.logs.String(), secret) {
			t.Errorf("the log has %q", secret)
		}
	}
	equal(t, "audit", a.strings(t, `SELECT action || ' ' || details::text FROM platform.audit_log
		WHERE action LIKE 'webhook.%' ORDER BY id`),
		[]string{`webhook.created {"name": "Site"}`, `webhook.secret_replaced {"name": "Site"}`})
	noErrors(t, a)
}

// Parallel publishers: no event is lost, and none is in two deliveries of one
// webhook.
func TestWebhookCollect(t *testing.T) {
	ctx := context.Background()
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	const count, publishers = 120, 6
	entries := make([]*cmsyv1.Entry, count)
	for i := range entries {
		entries[i] = c.product("entry "+strconv.Itoa(i), nil)
	}
	rc := newReceiver(t)
	// One sends after its time, one collects all. The test ends the collections
	// of the third one all the time, while the others publish.
	short := addHook(t, admin, rc.url+"/short", 1, published)
	often := addHook(t, admin, rc.url+"/often", 600, published)
	long := addHook(t, admin, rc.url+"/long", 600, published)

	var (
		wg   sync.WaitGroup
		next atomic.Int64
	)
	for range publishers {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				if _, err := c.publish(c.editor, entries[i], "en"); err != nil {
					t.Error("publish:", err)
				}
				// Slow enough for more than one collection of the short one.
				time.Sleep(200 * time.Millisecond)
			}
		})
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	for publishing := true; publishing; {
		select {
		case <-done:
			publishing = false
		case <-time.After(300 * time.Millisecond):
			hurry(t, a, long)
		}
	}

	// The long one has not sent yet. It shows the events so far.
	a.waitFor(t, "the collection has all events", func() bool {
		list := deliveries(t, admin, long)
		return len(list) == 1 && list[0].GetEventCount() == 100 &&
			len(a.strings(t, "SELECT id::text FROM platform.webhook_events WHERE webhook_id = $1", long.GetId())) == count
	})
	d := deliveries(t, admin, long)[0]
	equal(t, "status", d.GetStatus(), cmsyv1.DeliveryStatus_DELIVERY_STATUS_COLLECTING)
	equal(t, "events", d.GetEvents(), []cmsyv1.WebhookEvent{published})
	equal(t, "body", d.GetBody(), "")
	if wait := d.GetNextAttemptAt().AsTime().Sub(d.GetCreatedAt().AsTime()); wait < 9*time.Minute || wait > 10*time.Minute {
		t.Errorf("it collects for %v", wait)
	}
	wantCode(t, "send a collecting delivery again", sendAgain(admin, d.GetId()), connect.CodeFailedPrecondition)

	// The short one is done by itself.
	a.waitFor(t, "the short collections", func() bool {
		return len(a.strings(t, `SELECT id::text FROM platform.webhook_events WHERE webhook_id = $1
			UNION ALL SELECT id::text FROM platform.webhook_deliveries WHERE webhook_id = $1 AND status <> 'sent'`,
			short.GetId())) == 0
	})
	a.waitFor(t, "the frequent collections", func() bool {
		hurry(t, a, long)
		return len(a.strings(t, `SELECT id::text FROM platform.webhook_events WHERE webhook_id = $1
			UNION ALL SELECT id::text FROM platform.webhook_deliveries WHERE webhook_id = $1 AND status <> 'sent'`,
			often.GetId())) == 0
	})
	hurry(t, a)
	settle(t, a)

	seen := map[string]map[string]int{"/short": {}, "/often": {}, "/long": {}}
	requests := map[string]int{}
	for _, r := range rc.got() {
		requests[r.path]++
		body := r.read(t)
		equal(t, "truncated", body.Data.Truncated, r.path == "/long")
		for i, e := range body.Data.Events {
			seen[r.path][e.Entry.ID]++
			if i > 0 && e.At.Before(body.Data.Events[i-1].At) {
				t.Errorf("%s: the events are not in the order of the changes", r.path)
			}
		}
	}
	for _, path := range []string{"/short", "/often"} {
		for _, e := range entries {
			if n := seen[path][e.GetId()]; n != 1 {
				t.Errorf("%s: the entry is %d times in the requests", path, n)
			}
		}
		if requests[path] < 2 || requests[path] >= count/2 {
			t.Errorf("%s: %d requests", path, requests[path])
		}
		t.Logf("%s: %d entries in %d requests", path, count, requests[path])
	}
	equal(t, "one request with all", requests["/long"], 1)
	equal(t, "at most 100 events", len(seen["/long"]), 100)

	// One entry that changed many times: only the last event.
	rc2 := newReceiver(t)
	h := addHook(t, admin, rc2.url, 600, published, unpublished)
	e := c.get(entries[0].GetId())
	e = c.unpublish(e, "en")
	c.mustPublish(e, "en", "sr")
	c.unpublish(c.get(e.GetId()), "sr")
	a.waitFor(t, "the events", func() bool {
		list := deliveries(t, admin, h)
		return len(list) == 1 && len(a.strings(t,
			"SELECT id::text FROM platform.webhook_events WHERE webhook_id = $1", h.GetId())) == 3
	})
	hurry(t, a)
	equal(t, "last event", rc2.wait(t, a, 1)[0].events(t), []string{"entry.unpublished product " + e.GetId() + " [sr]"})

	// Turning off keeps the collected events in a delivery that can be sent.
	c.mustPublish(c.get(e.GetId()), "en")
	a.waitFor(t, "a new collection", func() bool { return len(deliveries(t, admin, h)) == 2 })
	updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Enabled = false })
	d = deliveries(t, admin, h)[0]
	equal(t, "status", d.GetStatus(), failedStatus)
	equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_WEBHOOK_OFF)
	equal(t, "events", d.GetEventCount(), int32(1))
	// The end of the collection has nothing to do.
	hurry(t, a)
	// While it is off, events are not kept.
	c.mustPublish(c.product("while off", nil), "en")
	wantCode(t, "send again while off", sendAgain(admin, d.GetId()), connect.CodeFailedPrecondition)
	updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Enabled = true })
	must(t, sendAgain(admin, d.GetId()))
	equal(t, "sent later", rc2.wait(t, a, 2)[1].header.Get("Webhook-Id"), d.GetId())
	settle(t, a)
	equal(t, "no more", len(rc2.got()), 2)
	_, err := admin.webhooks().DeleteWebhook(ctx, &cmsyv1.DeleteWebhookRequest{Id: h.GetId()})
	must(t, err)
	noErrors(t, a)
}

func TestWebhookOff(t *testing.T) {
	ctx := context.Background()
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	rc := newReceiver(t)

	// 410 Gone turns the webhook off and stops the other deliveries.
	rc.answer(http.StatusInternalServerError)
	h := addHook(t, admin, rc.url, 0, published)
	c.mustPublish(c.product("one", nil), "en")
	rc.wait(t, a, 1)
	one := deliveries(t, admin, h)[0].GetId()
	waitDelivery(t, a, admin, h, one, "the first attempt", func(d *cmsyv1.Delivery) bool { return d.GetAttempts() == 1 })
	rc.answer(http.StatusGone)
	test := sendTest(t, admin, h)
	d := waitDelivery(t, a, admin, h, test, "gone", has(failedStatus))
	equal(t, "status code", d.GetResponseStatus(), int32(410))
	found := findHook(t, admin, h.GetId())
	equal(t, "gone", found.GetGone(), true)
	equal(t, "off", found.GetSettings().GetEnabled(), false)
	d = deliveries(t, admin, h)[1]
	equal(t, "the other one", d.GetStatus(), failedStatus)
	equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_WEBHOOK_OFF)
	sent := len(rc.got())
	c.mustPublish(c.product("two", nil), "en")
	hurry(t, a)
	equal(t, "no delivery while off", len(deliveries(t, admin, h)), 2)
	// A test is sent also while it is off.
	rc.answer(http.StatusInternalServerError)
	test = sendTest(t, admin, h)
	d = waitDelivery(t, a, admin, h, test, "test", has(failedStatus))
	equal(t, "one attempt", d.GetAttempts(), int32(1))
	equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_STATUS)
	equal(t, "requests", len(rc.got()), sent+1)
	// Another change keeps the mark, turning on removes it.
	renamed := updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Name, s.Enabled = "Old site", false })
	equal(t, "still gone", renamed.GetGone(), true)
	on := updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Enabled = true })
	equal(t, "not gone", on.GetGone(), false)

	// Turning off during a request: the result counts, but there is no repeat.
	release := rc.block()
	rc.answer(http.StatusInternalServerError)
	sent = len(rc.got())
	c.mustPublish(c.product("three", nil), "en")
	rc.wait(t, a, sent+1)
	running := deliveries(t, admin, h)[0].GetId()
	updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Enabled = false })
	equal(t, "it runs", deliveries(t, admin, h)[0].GetStatus(), waitingStatus)
	release()
	d = waitDelivery(t, a, admin, h, running, "no repeat", has(failedStatus))
	equal(t, "attempts", d.GetAttempts(), int32(1))

	// Deletion of the webhook during a request.
	updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Enabled = true })
	release = rc.block()
	c.mustPublish(c.product("four", nil), "en")
	rc.wait(t, a, sent+2)
	_, err := admin.webhooks().DeleteWebhook(ctx, &cmsyv1.DeleteWebhookRequest{Id: h.GetId()})
	must(t, err)
	release()
	requestsDone := func() bool { running, _ := rc.state(); return running == 0 }
	a.waitFor(t, "the request ends", requestsDone)
	equal(t, "no deliveries", a.strings(t, "SELECT id::text FROM platform.webhook_deliveries"), []string{})

	// Deletion of the tenant during a request.
	addHook(t, admin, rc.url, 0, published)
	release = rc.block()
	c.mustPublish(c.product("five", nil), "en")
	sent = len(rc.wait(t, a, sent+3))
	_, err = c.root.tenants.DeleteTenant(ctx, &cmsyv1.DeleteTenantRequest{
		TenantId: a.strings(t, "SELECT id::text FROM platform.tenants WHERE slug = 'a'")[0], ConfirmSlug: "a",
	})
	must(t, err)
	release()
	a.waitFor(t, "the request ends", requestsDone)
	// Some rounds of the dispatcher.
	time.Sleep(3 * time.Second)
	equal(t, "no request after the deletion", len(rc.got()), sent)
	noErrors(t, a)
}

// A secret that cannot be decrypted, for example after CMSY_SECRET_KEY was
// lost, fails only the deliveries of its webhook. One new secret repairs it.
func TestWebhookLostSecret(t *testing.T) {
	ctx := context.Background()
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	broken, good := newReceiver(t), newReceiver(t)
	h := addHook(t, admin, broken.url, 0, published)
	other := addHook(t, admin, good.url, 0, published)
	// Not a sealed value of this key.
	a.exec(t, "UPDATE platform.webhooks SET secret = '\\x01ff' WHERE id = $1", h.GetId())

	c.mustPublish(c.product("one", nil), "en")
	good.wait(t, a, 1)
	lost := func(d *cmsyv1.Delivery) {
		t.Helper()
		equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_SECRET)
		equal(t, "attempts", d.GetAttempts(), int32(0))
	}
	first := deliveries(t, admin, h)[0].GetId()
	lost(waitDelivery(t, a, admin, h, first, "no secret", has(failedStatus)))
	lost(waitDelivery(t, a, admin, h, sendTest(t, admin, h), "test", has(failedStatus)))
	equal(t, "no request", len(broken.got()), 0)

	// The lost secret stays as the old one for 24 hours. It signs nothing.
	res, err := admin.webhooks().ReplaceWebhookSecret(ctx, &cmsyv1.ReplaceWebhookSecretRequest{Id: h.GetId()})
	must(t, err)
	must(t, sendAgain(admin, first))
	broken.wait(t, a, 1)[0].signedBy(t, res.GetSecret())
	waitDelivery(t, a, admin, h, first, "sent", has(sentStatus))
	settle(t, a)
	equal(t, "the other webhook", deliveries(t, admin, other)[0].GetStatus(), sentStatus)
	noErrors(t, a)
}

// A tenant with a slow receiver has at most 3 requests, and the others do not
// wait for it.
func TestWebhookFairness(t *testing.T) {
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	slow := newReceiver(t)
	release := slow.block()
	h := addHook(t, admin, slow.url, 0, published)
	a.tenant(t, c.root, "b")
	otherAdmin := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	fast := newReceiver(t)
	addHook(t, otherAdmin.browser, fast.url, 0, schemaChange)

	const count = 30
	for i := range count {
		c.mustPublish(c.product(strconv.Itoa(i), nil), "en")
	}
	a.waitFor(t, "3 requests run", func() bool { running, _ := slow.state(); return running == 3 })
	start := time.Now()
	_, err := otherAdmin.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: "de", Name: "Deutsch"})
	must(t, err)
	fast.wait(t, a, 1)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the other tenant waited %v", took)
	}
	// The waiting is no attempt.
	equal(t, "attempts of waiting deliveries",
		a.strings(t, "SELECT DISTINCT attempts::text FROM platform.webhook_deliveries WHERE status = 'waiting'"),
		[]string{"0"})
	release()
	start = time.Now()
	slow.wait(t, a, count)
	settle(t, a)
	t.Logf("%d deliveries after the release: %v", count, time.Since(start))
	equal(t, "requests", len(slow.got()), count)
	_, most := slow.state()
	equal(t, "requests at the same time", most, 3)
	for _, d := range deliveries(t, admin, h) {
		if d.GetStatus() != sentStatus || d.GetAttempts() != 1 {
			t.Errorf("delivery %v with %d attempts", d.GetStatus(), d.GetAttempts())
		}
	}
	noErrors(t, a)
}

// run starts a server that the test can stop.
func run(t *testing.T, cfg config.Config) (s *Server, address string, stop func()) {
	t.Helper()
	s, err := New(t.Context(), cfg, "test")
	must(t, err)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	must(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Serve: %v", err)
		}
		s.Close()
	})
	t.Cleanup(stop)
	return s, "http://" + listener.Addr().String(), stop
}

// Deliveries survive a stop of the server during a request.
func TestWebhookRestart(t *testing.T) {
	logs := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	cfg := testConfig(testenv.Database(t), testenv.VersityGW(t))
	cfg.WebhookAllowPrivate = true
	s, address, stop := run(t, cfg)
	a := &app{server: s, url: address, databaseURL: cfg.DatabaseURL, publicURL: cfg.PublicURL, logs: logs}
	root := a.admin(t)
	a.tenant(t, root, "a")
	admin := a.member(t, root, "a", cmsyv1.Role_ROLE_ADMIN)

	rc := newReceiver(t)
	h := addHook(t, admin.browser, rc.url, 0, schemaChange)
	rc.answer(http.StatusInternalServerError)
	rc.block()
	_, err := admin.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: "sr", Name: "Srpski"})
	must(t, err)
	first := rc.wait(t, a, 1)[0]
	start := time.Now()
	stop()
	if took := time.Since(start); took > shutdownTimeout {
		t.Errorf("the stop took %v", took)
	}
	// The request that the stop ended is no attempt.
	equal(t, "delivery", a.strings(t, `SELECT status || ' ' || attempts || ' ' || (claimed_until IS NULL)
		FROM platform.webhook_deliveries`), []string{"waiting 0 true"})

	rc.mu.Lock()
	rc.hold, rc.status = nil, http.StatusOK
	rc.mu.Unlock()
	_, address, _ = run(t, cfg)
	a.url = address
	again := rc.wait(t, a, 2)[1]
	equal(t, "same ID", again.header.Get("Webhook-Id"), first.header.Get("Webhook-Id"))
	equal(t, "same body", string(again.body), string(first.body))
	again.signedBy(t, h.secret)
	settle(t, a)
	equal(t, "delivery", a.strings(t, `SELECT status || ' ' || attempts FROM platform.webhook_deliveries`),
		[]string{"sent 1"})
	noErrors(t, a)
}

func TestWebhookSettings(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a, admin := c.app, c.admin.browser
	// The server refuses private addresses.
	create := func(address string) error {
		_, err := admin.webhooks().CreateWebhook(ctx, &cmsyv1.CreateWebhookRequest{
			Settings: &cmsyv1.WebhookSettings{Name: "x", Url: address, Events: []cmsyv1.WebhookEvent{published}, Enabled: true},
		})
		return err
	}
	for _, address := range []string{
		"http://localhost/", "http://127.0.0.1:8080/", "https://[::1]/", "http://169.254.169.254/latest/meta-data/",
		"https://10.0.0.1/", "https://192.168.1.1/", "https://[fd00::1]/", "https://[::ffff:127.0.0.1]/",
	} {
		wantReason(t, address, create(address), cmsyv1.ErrorReason_ERROR_REASON_ADDRESS_NOT_ALLOWED)
	}
	for _, address := range []string{
		"http://2130706433/", "http://0x7f.0.0.1/", "http://127.1/", "https://user:password@example.invalid/",
		"ftp://example.invalid/", "https://example.invalid/#part", "https://example.invalid/a b", "https://",
	} {
		wantCode(t, address, create(address), connect.CodeInvalidArgument)
	}

	// At most 20, also with requests at the same time.
	var (
		wg           sync.WaitGroup
		made, beyond atomic.Int64
	)
	for range 30 {
		wg.Go(func() {
			err := create("https://hooks.example.invalid/")
			switch {
			case err == nil:
				made.Add(1)
			case reason(err) == cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED:
				beyond.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	equal(t, "made", made.Load(), int64(20))
	equal(t, "refused", beyond.Load(), int64(10))
	res, err := admin.webhooks().ListWebhooks(ctx, &cmsyv1.ListWebhooksRequest{})
	must(t, err)
	equal(t, "webhooks", len(res.GetWebhooks()), 20)
	h := hook{Webhook: res.GetWebhooks()[0]}

	// An address that became private is refused before the request: the dialer
	// checks it. The secret stays sealed in the database.
	rc := newReceiver(t)
	a.exec(t, "UPDATE platform.webhooks SET url = $1 WHERE id = $2", rc.url, h.GetId())
	test := sendTest(t, admin, h)
	d := waitDelivery(t, a, admin, h, test, "refused", has(failedStatus))
	equal(t, "problem", d.GetProblem(), cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_ADDRESS_NOT_ALLOWED)
	equal(t, "status code", d.GetResponseStatus(), int32(0))
	equal(t, "requests", len(rc.got()), 0)
	// The stored address can be saved again, for example to turn it off.
	h.Webhook = findHook(t, admin, h.GetId())
	off := updateHook(t, admin, h, func(s *cmsyv1.WebhookSettings) { s.Enabled = false })
	equal(t, "off", off.GetSettings().GetEnabled(), false)
	_, err = admin.webhooks().UpdateWebhook(ctx, &cmsyv1.UpdateWebhookRequest{
		Id: h.GetId(), Settings: &cmsyv1.WebhookSettings{
			Name: "x", Url: "http://127.0.0.2/", Events: []cmsyv1.WebhookEvent{published},
		},
	})
	wantReason(t, "a new private address", err, cmsyv1.ErrorReason_ERROR_REASON_ADDRESS_NOT_ALLOWED)

	// The deployment admin has no right.
	_, err = c.root.on("a").webhooks().ListWebhooks(ctx, &cmsyv1.ListWebhooksRequest{})
	wantCode(t, "the deployment admin", err, connect.CodePermissionDenied)
	// The admin of another tenant cannot see or change them.
	a.tenant(t, c.root, "b")
	b := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN).browser
	listed, err := b.webhooks().ListWebhooks(ctx, &cmsyv1.ListWebhooksRequest{})
	must(t, err)
	equal(t, "webhooks of b", len(listed.GetWebhooks()), 0)
	_, err = b.webhooks().ListDeliveries(ctx, &cmsyv1.ListDeliveriesRequest{WebhookId: h.GetId()})
	wantCode(t, "deliveries", err, connect.CodeNotFound)
	wantCode(t, "send again", sendAgain(b, test), connect.CodeNotFound)
	_, err = b.webhooks().SendTestWebhook(ctx, &cmsyv1.SendTestWebhookRequest{Id: h.GetId()})
	wantCode(t, "test", err, connect.CodeNotFound)
	_, err = b.webhooks().UpdateWebhook(ctx, &cmsyv1.UpdateWebhookRequest{Id: h.GetId(), Settings: h.GetSettings()})
	wantCode(t, "update", err, connect.CodeNotFound)
	_, err = b.webhooks().ReplaceWebhookSecret(ctx, &cmsyv1.ReplaceWebhookSecretRequest{Id: h.GetId()})
	wantCode(t, "secret", err, connect.CodeNotFound)
	_, err = b.webhooks().DeleteWebhook(ctx, &cmsyv1.DeleteWebhookRequest{Id: h.GetId()})
	wantCode(t, "delete", err, connect.CodeNotFound)
	// Row-level security: the role of a tenant sees no row of another one, and
	// cannot point to its webhook.
	tenant, err := a.server.db.TenantBySlug(ctx, "b")
	must(t, err)
	for _, table := range []string{"webhooks", "webhook_deliveries", "webhook_events"} {
		var n int
		must(t, a.server.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM platform."+table).Scan(&n)
		}))
		equal(t, table+" of another tenant", n, 0)
	}
	err = a.server.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO platform.webhook_events (tenant_id, webhook_id, event, created_at)
			VALUES ($1, $2, '{}', now())`, tenant.ID, uuid.MustParse(h.GetId()))
		return err
	})
	if err == nil {
		t.Error("an event for the webhook of another tenant was added")
	}

	// The daily job removes old deliveries.
	sendTest(t, admin, h)
	settle(t, a)
	a.exec(t, "UPDATE platform.webhook_deliveries SET created_at = now() - interval '31 days' WHERE id = $1", test)
	a.runJob(t, "cmsy.daily")
	list := deliveries(t, admin, h)
	equal(t, "after the cleanup", len(list), 1)
	if list[0].GetId() == test {
		t.Error("the new delivery was removed")
	}
	noErrors(t, a)
}

// A publishing of one language can change the shared fields, which all
// published languages show.
func TestWebhookLocales(t *testing.T) {
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	c.makeType("note", textField("title", translated))
	rc := newReceiver(t)
	addHook(t, admin, rc.url, 0, published)
	next := 0
	expect := func(step string, events ...string) {
		t.Helper()
		next++
		equal(t, step, rc.wait(t, a, next)[next-1].events(t), events)
	}

	// A product has a shared field: the photo.
	e := c.mustPublish(c.product("bread", nil), "en", "sr")
	expect("both languages", "entry.published product "+e.GetId()+" [en sr]")
	photo := c.writer.upload(t, "photo.jpg", testfiles.JPEG(t, 40, 30))
	c.mustPublish(c.mustSave(c.writer, e, obj{"photo": photo.GetId()}, nil), "en")
	expect("one language with shared fields", "entry.published product "+e.GetId()+" [en sr]")

	// A note has only translated fields.
	n := c.mustPublish(c.mustCreate("note", nil, map[string]obj{"en": {"title": "a"}, "sr": {"title": "b"}}), "en", "sr")
	expect("both languages", "entry.published note "+n.GetId()+" [en sr]")
	c.mustPublish(c.mustSave(c.writer, n, nil, map[string]obj{"en": {"title": "c"}}), "en")
	expect("one language without shared fields", "entry.published note "+n.GetId()+" [en]")
}

// Much work of one tenant, with a receiver that never answers, does not delay
// the webhooks of another tenant.
func TestWebhookFlood(t *testing.T) {
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	slow := newReceiver(t)
	release := slow.block()
	defer release()
	h := addHook(t, admin, slow.url, 0, published)
	collecting := addHook(t, admin, slow.url, 1, unpublished)
	a.tenant(t, c.root, "b")
	other := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	fast := newReceiver(t)
	addHook(t, other.browser, fast.url, 0, schemaChange)

	const waiting, events = 20_000, 10_000
	a.sql(t, func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `INSERT INTO platform.webhook_deliveries
				(tenant_id, webhook_id, status, events, body, created_at, next_attempt_at)
			SELECT tenant_id, id, 'waiting', '[]', '{}', now(), now()
			FROM platform.webhooks, generate_series(1, $2::int) WHERE id = $1`, h.GetId(), waiting)
		if err != nil {
			return err
		}
		_, err = conn.Exec(ctx, `INSERT INTO platform.webhook_events (tenant_id, webhook_id, event, created_at)
			SELECT tenant_id, id, jsonb_build_object('type', 'entry.unpublished', 'at', now(),
				'entry', jsonb_build_object('id', gen_random_uuid(), 'type', 'product')), now()
			FROM platform.webhooks, generate_series(1, $2::int) WHERE id = $1`, collecting.GetId(), events)
		return err
	})
	for i, code := range []string{"de", "fr", "it", "es"} {
		start := time.Now()
		_, err := other.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: code, Name: code})
		must(t, err)
		fast.wait(t, a, i+1)
		took := time.Since(start)
		t.Logf("the event of the other tenant after %v", took)
		if took > 5*time.Second {
			t.Errorf("the other tenant waited %v", took)
		}
	}
	a.waitFor(t, "the collection", func() bool {
		return len(a.strings(t, "SELECT id::text FROM platform.webhook_events LIMIT 1")) == 0
	})
	running, most := slow.state()
	equal(t, "requests of the slow tenant", running, 3)
	equal(t, "at most", most, 3)
	noErrors(t, a)
}

// The webhooks add little to the transaction of a change.
func TestWebhookPublishTime(t *testing.T) {
	c := hooksCMS(t)
	a, admin := c.app, c.admin.browser
	const count = 30
	publish := func(name string) time.Duration {
		entries := make([]*cmsyv1.Entry, count)
		for i := range entries {
			entries[i] = c.product(name+strconv.Itoa(i), nil)
		}
		took := make([]time.Duration, count)
		for i, e := range entries {
			start := time.Now()
			c.mustPublish(e, "en")
			took[i] = time.Since(start)
		}
		slices.Sort(took)
		return took[count/2]
	}
	without := publish("without")
	rc := newReceiver(t)
	for i := range 20 {
		addHook(t, admin, rc.url, int32(i%2), published)
	}
	with := publish("with")
	t.Logf("median of a publishing: %v without webhooks, %v with 20", without, with)
	if with > 3*without+50*time.Millisecond {
		t.Errorf("a publishing takes %v with 20 webhooks, %v without", with, without)
	}
	rc.wait(t, a, 10*count+10)
	settle(t, a)
	noErrors(t, a)
}

// Two servers on one database send each event one time.
func TestWebhookTwoServers(t *testing.T) {
	logs := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	cfg := testConfig(testenv.Database(t), testenv.VersityGW(t))
	cfg.WebhookAllowPrivate = true
	s, address, _ := run(t, cfg)
	a := &app{server: s, url: address, databaseURL: cfg.DatabaseURL, publicURL: cfg.PublicURL, logs: logs}
	root := a.admin(t)
	a.tenant(t, root, "a")
	admin := a.member(t, root, "a", cmsyv1.Role_ROLE_ADMIN)
	run(t, cfg)

	rc := newReceiver(t)
	addHook(t, admin.browser, rc.url+"/now", 0, schemaChange)
	collected := addHook(t, admin.browser, rc.url+"/later", 1, schemaChange)
	const count = 40
	for i := range count {
		code := string([]byte{'q', 'a' + byte(i/26), 'a' + byte(i%26)})
		_, err := admin.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: code, Name: code})
		must(t, err)
		time.Sleep(50 * time.Millisecond)
	}
	settle(t, a)
	ids := map[string]bool{}
	var now, events int
	for _, r := range rc.got() {
		id := r.header.Get("Webhook-Id")
		if ids[id] {
			t.Errorf("the delivery %s was sent two times", id)
		}
		ids[id] = true
		if r.path == "/now" {
			now++
		} else {
			events += len(r.read(t).Data.Events)
		}
	}
	equal(t, "requests without collection", now, count)
	// All changes of the schema are one kind of event with one subject, so a
	// collection has one of them.
	if n := len(deliveries(t, admin.browser, collected)); events != n || n < 1 {
		t.Errorf("%d events in %d collections", events, n)
	}
	noErrors(t, a)
}
