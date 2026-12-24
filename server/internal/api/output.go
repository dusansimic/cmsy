// How an answer is made and sent with a limit of its size.

package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"time"
)

const (
	// envelope is the room of an answer besides its entries: the cursor or the
	// token, and the IDs of deleted entries.
	envelope = 128 << 10

	// A client gets sendBase for the start, and sendPerMB for each MB that it
	// got, so a slow one does not keep the room of an answer for a long time.
	sendBase  = 10 * time.Second
	sendPerMB = 4 * time.Second
	sendChunk = 256 << 10
)

var errTooLarge = errors.New("the answer is too large")

func tooLarge() *problem {
	return newProblem(http.StatusBadRequest, codeTooLarge, "The answer would be larger than 20 MB. "+
		"Use a smaller limit, fewer includes or the parameter fields. /content/{type}/{id} gives one entry.")
}

// limitedBuffer is a buffer that refuses to grow past max.
type limitedBuffer struct {
	bytes.Buffer

	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.max-b.Len() {
		return 0, errTooLarge
	}
	return b.Buffer.Write(p)
}

// encode writes a value as JSON with at most limit bytes. The encoder writes
// while it reads the value, so a value that is too large costs about limit
// bytes, also if it has the same large parts many times.
func encode(value any, limit int) (jsontext.Value, error) {
	out := &limitedBuffer{max: limit}
	err := json.MarshalWrite(out, value, json.Deterministic(true))
	if errors.Is(err, errTooLarge) {
		return nil, tooLarge()
	}
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// meter counts the bytes of the parts of an answer while it is made.
type meter struct {
	room *hold
	// held is the size of all parts in the memory.
	held, max int
}

func (m *meter) add(ctx context.Context, n int) error {
	// A part is at most 3 times in the memory: an included entry of the second
	// level is also in its parent and in the entry of the list.
	if m.held += n; m.held > 3*m.max {
		return tooLarge()
	}
	return m.room.resize(ctx, int64(m.held))
}

// send writes the body in parts. The time limit moves with the data that the
// client took.
func send(w http.ResponseWriter, body []byte, base, perMB time.Duration) error {
	controller := http.NewResponseController(w)
	start := time.Now()
	for done := 0; done < len(body); {
		end := min(done+sendChunk, len(body))
		limit := start.Add(base + time.Duration(end)*perMB/(1<<20))
		// A writer of a test has no time limit.
		if err := controller.SetWriteDeadline(limit); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := w.Write(body[done:end]); err != nil {
			return err
		}
		done = end
	}
	return nil
}
