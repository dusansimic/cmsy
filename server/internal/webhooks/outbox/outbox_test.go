package outbox

import (
	"strings"
	"testing"
	"time"
	"uuid"
)

func TestMerge(t *testing.T) {
	a, b := uuid.NewV7(), uuid.NewV7()
	entry := func(kind string, id uuid.UUID) Event {
		return Event{Type: kind, Entry: &Entry{ID: id, Type: "product"}}
	}
	// The same ID as an entry is another subject.
	asset := Event{Type: AssetChanged, Asset: &Asset{ID: a}}
	schema := Event{Type: SchemaChanged}

	merged, truncated := Merge([]Event{
		entry(EntryPublished, a), schema, entry(EntryPublished, b), asset, entry(EntryUnpublished, a), schema,
	})
	var got []string
	for _, e := range merged {
		got = append(got, e.subject()+" "+e.Type)
	}
	want := []string{
		"entry " + b.String() + " entry.published", "asset " + a.String() + " asset.changed",
		"entry " + a.String() + " entry.unpublished", "schema.changed schema.changed",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || truncated {
		t.Errorf("merged %v, %v", got, truncated)
	}

	many := make([]Event, 0, MaxEvents+1)
	for range MaxEvents {
		many = append(many, entry(EntryPublished, uuid.NewV7()))
	}
	if merged, truncated := Merge(many); len(merged) != MaxEvents || truncated {
		t.Errorf("%d events: %d, %v", MaxEvents, len(merged), truncated)
	}
	many = append(many, entry(EntryPublished, uuid.NewV7()))
	if merged, truncated := Merge(many); len(merged) != MaxEvents || !truncated {
		t.Errorf("one more: %d, %v", len(merged), truncated)
	}
}

func TestBody(t *testing.T) {
	id := uuid.MustParse("0199aaaa-0000-7000-8000-000000000001")
	at := time.Date(2026, 12, 24, 10, 30, 0, 123456789, time.FixedZone("CET", 3600))
	body, listed, err := Body(ContentChanged, "bakery", at, []Event{
		{Type: EntryPublished, At: stamp(at), Entry: &Entry{ID: id, Type: "product"}, Locales: []string{"en"}},
		{Type: EntryDeleted, At: stamp(at), Entry: &Entry{ID: uuid.Nil(), Type: "page"}, Locales: []string{}},
		{Type: AssetChanged, At: stamp(at), Asset: &Asset{ID: id}},
		{Type: SchemaChanged, At: stamp(at)},
	})
	if err != nil {
		t.Fatal(err)
	}
	const when = `"at":"2026-12-24T09:30:00.123Z"`
	events := `[{"type":"entry.published",` + when + `,"entry":{"id":"` + id.String() + `","type":"product"},"locales":["en"]},` +
		`{"type":"entry.deleted",` + when + `,"entry":{"id":"00000000-0000-0000-0000-000000000000","type":"page"},"locales":[]},` +
		`{"type":"asset.changed",` + when + `,"asset":{"id":"` + id.String() + `"}},` +
		`{"type":"schema.changed",` + when + `}]`
	want := `{"type":"content.changed","timestamp":"2026-12-24T09:30:00.123Z","data":{"tenant":"bakery","events":` +
		events + `,"truncated":false}}`
	if string(body) != want || string(listed) != events {
		t.Errorf("body %s\nlisted %s", body, listed)
	}

	body, listed, err = Body(Test, "bakery", at, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = `{"type":"webhook.test","timestamp":"2026-12-24T09:30:00.123Z",` +
		`"data":{"tenant":"bakery","events":[],"truncated":false}}`
	if string(body) != want || string(listed) != "[]" {
		t.Errorf("test body %s, %s", body, listed)
	}
}
