// The query parameters of the content API. An unknown or a repeated parameter is
// an error, so that a typing error does not give a wrong result without a
// message.

package api

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dusansimic/cmsy/server/internal/content"
)

// The parameters.
const (
	paramLocale   = "locale"
	paramFallback = "fallback"
	paramRichText = "richtext"
	paramFields   = "fields"
	paramInclude  = "include"
	paramStatus   = "status"
	paramLimit    = "limit"
	paramCursor   = "cursor"
	paramSort     = "sort"
	paramSince    = "since"
	// paramFilter stands for all filter[name][op].
	paramFilter = "filter"
)

// The parameters of each route.
var (
	entryParams = []string{
		paramLocale, paramFallback, paramRichText, paramFields, paramInclude, paramStatus,
	}
	listParams = append(slices.Clone(entryParams), paramLimit, paramCursor, paramSort, paramFilter)
	syncParams = []string{paramLocale, paramFallback, paramRichText, paramFields, paramLimit, paramSince}
)

// The values of richtext.
const (
	richJSON = "json"
	richHTML = "html"
	richBoth = "both"
)

const (
	statusPublished = "published"
	statusDraft     = "draft"

	defaultLimit     = 20
	maxLimit         = 100
	defaultSyncLimit = 100
	maxSyncLimit     = 500
	// maxNames is more than the fields of a type.
	maxNames = 500
)

// params are the parameters of one request.
type params struct {
	// locale is empty for the default language.
	locale   string
	fallback bool
	richText string
	// fields are the wanted fields. nil is all.
	fields  []string
	include []string
	draft   bool
	// limit is 0 without the parameter.
	limit   int
	cursor  string
	since   string
	sort    []string
	filters []content.Filter
}

var filterPattern = regexp.MustCompile(`^filter\[([a-z0-9_]+)\]\[([a-z]+)\]$`)

// names reads a list of names, separated by commas.
func names(param, value string) ([]string, error) {
	list := strings.Split(value, ",")
	if len(list) > maxNames {
		return nil, wrongParameter(param, "The list is too long.")
	}
	for _, name := range list {
		if name == "" {
			return nil, wrongParameter(param, "The list has an empty name.")
		}
	}
	return list, nil
}

// limit reads a number from 1 to most.
func limit(value string, most int) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > most || value != strconv.Itoa(n) {
		return 0, wrongParameter(paramLimit, "The limit is a number from 1 to "+strconv.Itoa(most)+".")
	}
	return n, nil
}

// parseParams reads the query of a request. allowed are the parameters of the
// route and maxRows is its largest limit.
func parseParams(query string, allowed []string, maxRows int) (params, error) {
	out := params{richText: richJSON}
	values, err := url.ParseQuery(query)
	if err != nil {
		return out, wrongParameter("", "The query of the address is wrong.")
	}
	// Always the same error for the same query.
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		name := key
		filter := filterPattern.FindStringSubmatch(key)
		if filter != nil {
			name = paramFilter
		}
		if !slices.Contains(allowed, name) || filter == nil && key == paramFilter {
			return out, wrongParameter(key, "There is no such parameter here.")
		}
		if len(values[key]) != 1 {
			return out, wrongParameter(key, "The parameter is there more than one time.")
		}
		value := values[key][0]
		if filter != nil {
			out.filters = append(out.filters, content.Filter{Name: filter[1], Op: filter[2], Value: value})
			continue
		}
		if value == "" {
			return out, wrongParameter(key, "The parameter is empty.")
		}
		switch key {
		case paramLocale:
			out.locale = value
		case paramFallback:
			if value != "default" {
				return out, wrongParameter(key, "The only value is default.")
			}
			out.fallback = true
		case paramRichText:
			if value != richJSON && value != richHTML && value != richBoth {
				return out, wrongParameter(key, "The value is json, html or both.")
			}
			out.richText = value
		case paramFields:
			if out.fields, err = names(key, value); err != nil {
				return out, err
			}
		case paramInclude:
			if out.include, err = names(key, value); err != nil {
				return out, err
			}
		case paramStatus:
			if value != statusPublished && value != statusDraft {
				return out, wrongParameter(key, "The value is published or draft.")
			}
			out.draft = value == statusDraft
		case paramLimit:
			if out.limit, err = limit(value, maxRows); err != nil {
				return out, err
			}
		case paramCursor:
			out.cursor = value
		case paramSince:
			out.since = value
		case paramSort:
			if out.sort, err = names(key, value); err != nil {
				return out, err
			}
		}
	}
	if len(out.filters) > content.MaxFilters {
		return out, wrongParameter(paramFilter, "There are too many filters.")
	}
	return out, nil
}

// noParameters refuses every query parameter.
func (c *call) noParameters() error {
	_, err := parseParams(c.request.URL.RawQuery, nil, 0)
	return err
}
