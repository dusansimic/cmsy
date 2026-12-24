// The parameter include: paths through relation fields whose entries are in the
// answer in full.

package api

import (
	"slices"
	"strings"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// The limits of include.
const (
	maxIncludePaths = 10
	maxIncludeDepth = 2
	// maxIncluded is the largest number of included entries in one answer.
	maxIncluded = 1000
)

// include is the tree of the paths. The keys are names of fields. For a blocks
// field, the names below are those of fields inside its blocks, on any level.
type include map[string]include

// merged gives the tree with the paths of both.
func (a include) merged(b include) include {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	out := include{}
	for name, sub := range a {
		out[name] = sub
	}
	for name, sub := range b {
		if old, ok := out[name]; ok {
			sub = old.merged(sub)
		}
		out[name] = sub
	}
	return out
}

// key names a tree, so that equal trees have the same key.
func (a include) key() string {
	names := make([]string, 0, len(a))
	for name := range a {
		names = append(names, name)
	}
	slices.Sort(names)
	var out strings.Builder
	for _, name := range names {
		out.WriteString(name + "(" + a[name].key() + ")")
	}
	return out.String()
}

// parseInclude checks the paths against the fields of the type.
func parseInclude(types typeSet, fields []schema.Field, paths []string) (include, error) {
	if len(paths) > maxIncludePaths {
		return nil, wrongParameter(paramInclude, "There are too many paths.")
	}
	out := include{}
	for _, path := range paths {
		node := out
		// The fields that the next name can be.
		current := fields
		depth := 0
		parts := strings.Split(path, ".")
		for i, name := range parts {
			var (
				next                    []schema.Field
				relation, media, blocks bool
			)
			for _, f := range current {
				if f.Name != name || f.Hidden {
					continue
				}
				switch f.Kind {
				case schema.Relation:
					t, ok := types.byID(f.Settings.Target)
					if !ok || t.Hidden {
						continue
					}
					if types.anonymous && !t.Public {
						return nil, newProblem(401, codeTokenRequired, "This include needs a token.")
					}
					relation = true
					next = append(next, visible(t)...)
				case schema.Media:
					media = true
				case schema.Blocks:
					blocks = true
					for _, t := range types.blockTypes([]schema.Field{f}) {
						next = append(next, visible(t)...)
					}
				}
			}
			last := i == len(parts)-1
			switch {
			case last && !relation && !media, !last && !relation && !blocks:
				return nil, wrongParameter(paramInclude,
					"A path goes through relation and blocks fields and ends at a relation or media field.")
			case relation:
				depth++
			}
			if depth > maxIncludeDepth {
				return nil, wrongParameter(paramInclude, "A path has at most 2 relations.")
			}
			if node[name] == nil {
				node[name] = include{}
			}
			node, current = node[name], next
		}
	}
	return out, nil
}
