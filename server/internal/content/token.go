// The page tokens of the lists. A token has the position of the last entry of a
// page. A client can change it, so every part is checked, and its values only
// go into statements as arguments.

package content

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// cursorKind is the order of a list. The kinds of the entry lists are the
// numbers of EntrySort.
type cursorKind byte

const (
	cursorReady    cursorKind = 100
	cursorSentBack cursorKind = 101
)

const (
	tokenVersion = 1
	// header is the version, the kind and the ID.
	tokenHeader = 2 + len(uuid.UUID{})
)

// kindOf is the kind of the entry list with the order.
func kindOf(sort cmsyv1.EntrySort) cursorKind {
	return cursorKind(sort) //nolint:gosec // The enum has only small numbers.
}

type cursor struct {
	kind cursorKind
	id   uuid.UUID
	// at is for the orders by time, title for the orders by title.
	at    time.Time
	title string
}

func (k cursorKind) byTitle() bool {
	switch cmsyv1.EntrySort(k) {
	case cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC, cmsyv1.EntrySort_ENTRY_SORT_TITLE_DESC:
		return true
	default:
		return false
	}
}

func (c cursor) token() string {
	out := append([]byte{tokenVersion, byte(c.kind)}, c.id[:]...)
	if c.kind.byTitle() {
		out = append(out, c.title...)
	} else {
		out = binary.BigEndian.AppendUint64(out, uint64(c.at.UnixMicro()))
	}
	return base64.RawURLEncoding.EncodeToString(out)
}

func decodeCursor(token string, kind cursorKind) (cursor, error) {
	wrong := rpcerr.Invalid("the page token is wrong")
	in, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(in) < tokenHeader || in[0] != tokenVersion || cursorKind(in[1]) != kind {
		return cursor{}, wrong
	}
	out := cursor{kind: kind, id: uuid.UUID(in[2:tokenHeader])}
	payload := in[tokenHeader:]
	if kind.byTitle() {
		out.title = string(payload)
		if !utf8.ValidString(out.title) || strings.ContainsRune(out.title, 0) ||
			utf8.RuneCountInString(out.title) > sortLength {
			return cursor{}, wrong
		}
		return out, nil
	}
	if len(payload) != 8 {
		return cursor{}, wrong
	}
	out.at = time.UnixMicro(int64(binary.BigEndian.Uint64(payload))).UTC() //nolint:gosec // Any number is checked below.
	if !validYear(out.at) {
		return cursor{}, wrong
	}
	return out, nil
}
