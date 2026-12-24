// The parts of the types that a request can see.

package api

import (
	"slices"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// typeSet is the types of a tenant for one kind of access.
type typeSet struct {
	types []schema.ContentType
	// anonymous has no token and sees only public types.
	anonymous bool
}

func (s typeSet) byID(id uuid.UUID) (schema.ContentType, bool) {
	i := slices.IndexFunc(s.types, func(t schema.ContentType) bool { return t.ID == id })
	if i < 0 {
		return schema.ContentType{}, false
	}
	return s.types[i], true
}

// shows tells if the request can read entries of the type.
func (s typeSet) shows(t schema.ContentType) bool {
	return !t.Hidden && t.Kind != schema.Block && (!s.anonymous || t.Public)
}

// content gives a type whose entries the request can read.
func (s typeSet) content(id uuid.UUID) (schema.ContentType, bool) {
	t, ok := s.byID(id)
	if !ok || !s.shows(t) {
		return schema.ContentType{}, false
	}
	return t, true
}

// contentByName is content by the name of the type.
func (s typeSet) contentByName(name string) (schema.ContentType, bool) {
	i := slices.IndexFunc(s.types, func(t schema.ContentType) bool { return t.Name == name && s.shows(t) })
	if i < 0 {
		return schema.ContentType{}, false
	}
	return s.types[i], true
}

// block gives a block type that is not hidden.
func (s typeSet) block(id uuid.UUID) (schema.ContentType, bool) {
	t, ok := s.byID(id)
	if !ok || t.Hidden || t.Kind != schema.Block {
		return schema.ContentType{}, false
	}
	return t, true
}

// visible gives the fields of a type that are not hidden.
func visible(t schema.ContentType) []schema.Field {
	return slices.DeleteFunc(slices.Clone(t.Fields), func(f schema.Field) bool { return f.Hidden })
}

// blockTypes gives the block types that values of the fields can have, on all
// levels.
func (s typeSet) blockTypes(fields []schema.Field) []schema.ContentType {
	var out []schema.ContentType
	seen := map[uuid.UUID]bool{}
	var walk func(fields []schema.Field)
	walk = func(fields []schema.Field) {
		for _, f := range fields {
			if f.Kind != schema.Blocks || f.Hidden {
				continue
			}
			for _, id := range f.Settings.BlockTypes {
				if t, ok := s.block(id); ok && !seen[id] {
					seen[id] = true
					out = append(out, t)
					walk(t.Fields)
				}
			}
		}
	}
	walk(fields)
	return out
}
