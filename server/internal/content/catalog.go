package content

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// maxCachedTenants limits the memory of the cache. It is more than the 300
// tenants of the design target, so that one server keeps the catalog of all.
const maxCachedTenants = 512

// catalog has the types and the languages of one version of a tenant schema.
// Many requests share it, so nothing changes it.
type catalog struct {
	version int64
	// types has all types, also the hidden ones.
	types []schema.ContentType
	// languages has the codes of the visible languages, the default first.
	languages []string
}

func (c *catalog) typ(id uuid.UUID) (schema.ContentType, bool) {
	i := slices.IndexFunc(c.types, func(t schema.ContentType) bool { return t.ID == id })
	if i < 0 {
		return schema.ContentType{}, false
	}
	return c.types[i], true
}

// visibleType gives a type that has entries and is not hidden.
func (c *catalog) visibleType(id uuid.UUID) (schema.ContentType, bool) {
	t, ok := c.typ(id)
	if !ok || t.Hidden || t.Kind == schema.Block {
		return schema.ContentType{}, false
	}
	return t, true
}

// blockType gives a block type, also a hidden one.
func (c *catalog) blockType(id uuid.UUID) (schema.ContentType, bool) {
	t, ok := c.typ(id)
	if !ok || t.Kind != schema.Block {
		return schema.ContentType{}, false
	}
	return t, true
}

// visibleTypes are the types of visibleType.
func (c *catalog) visibleTypes() []uuid.UUID {
	ids := []uuid.UUID{}
	for _, t := range c.types {
		if !t.Hidden && t.Kind != schema.Block {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// preference is the order of the languages for a value: the requested language,
// then the default, then the others. requested can be empty.
func (c *catalog) preference(requested string) []string {
	if requested == "" || !slices.Contains(c.languages, requested) {
		return c.languages
	}
	out := []string{requested}
	for _, code := range c.languages {
		if code != requested {
			out = append(out, code)
		}
	}
	return out
}

// sorted keeps the visible languages of codes, in the order of the languages.
func (c *catalog) sorted(codes []string) []string {
	var out []string
	for _, code := range c.languages {
		if slices.Contains(codes, code) {
			out = append(out, code)
		}
	}
	return out
}

// catalogCache keeps the catalog of the tenants that were used last.
type catalogCache struct {
	mu      sync.Mutex
	clock   uint64
	entries map[uuid.UUID]*cachedCatalog
}

type cachedCatalog struct {
	catalog *catalog
	used    uint64
}

// get returns the catalog of the version of the schema. tx is a transaction of
// InTenantSchema, so the version cannot change while it reads.
func (c *catalogCache) get(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, version int64) (*catalog, error) {
	if found := c.find(tenantID, version); found != nil {
		return found, nil
	}
	types, err := schema.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	locales, err := tenantdb.New(tx).ListLocales(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the languages: %w", err)
	}
	out := &catalog{version: version, types: types}
	for _, l := range locales {
		if !l.Hidden {
			out.languages = append(out.languages, l.Code)
		}
	}
	c.store(tenantID, out)
	return out, nil
}

func (c *catalogCache) find(tenantID uuid.UUID, version int64) *catalog {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[tenantID]
	if !ok || e.catalog.version != version {
		return nil
	}
	c.clock++
	e.used = c.clock
	return e.catalog
}

func (c *catalogCache) store(tenantID uuid.UUID, value *catalog) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[uuid.UUID]*cachedCatalog{}
	}
	if _, ok := c.entries[tenantID]; !ok && len(c.entries) >= maxCachedTenants {
		var oldest uuid.UUID
		used := c.clock + 1
		for id, e := range c.entries {
			if e.used < used {
				oldest, used = id, e.used
			}
		}
		delete(c.entries, oldest)
	}
	c.clock++
	c.entries[tenantID] = &cachedCatalog{catalog: value, used: c.clock}
}
