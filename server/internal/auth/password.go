package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect/v2"
	"golang.org/x/crypto/argon2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// The argon2id parameters of the OWASP Password Storage Cheat Sheet: 19 MiB,
// 2 iterations, 1 thread. A login replaces a hash with other parameters.
const (
	argonMemory  = 19 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	saltBytes    = 16
	keyBytes     = 32

	// parallelHashes limits the memory that logins can use at once.
	parallelHashes = 4
	// maxWaiting limits the logins that wait for a hash. A longer queue only
	// makes each login slow.
	maxWaiting = 64
	// maxMemory refuses a damaged hash that would use too much memory.
	maxMemory = 1 << 20 // KiB
)

var (
	hashSlots = make(chan struct{}, parallelHashes)
	hashQueue = make(chan struct{}, maxWaiting)
)

// takeHashSlot waits for one of the hash slots. It refuses at once if too many
// wait already.
func takeHashSlot(ctx context.Context) error {
	select {
	case hashSlots <- struct{}{}:
		return nil
	default:
	}
	select {
	case hashQueue <- struct{}{}:
		defer func() { <-hashQueue }()
	default:
		return rpcerr.New(connect.CodeUnavailable, cmsyv1.ErrorReason_ERROR_REASON_SERVER_BUSY,
			"the server is busy, try again later")
	}
	select {
	case hashSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type passwordHash struct {
	memory, time uint32
	threads      uint8
	salt, key    []byte
}

func (h passwordHash) String() string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, h.memory, h.time, h.threads,
		base64.RawStdEncoding.EncodeToString(h.salt), base64.RawStdEncoding.EncodeToString(h.key))
}

// newHash has the current parameters, a random salt and an empty key.
func newHash() passwordHash {
	h := passwordHash{memory: argonMemory, time: argonTime, threads: argonThreads, salt: make([]byte, saltBytes)}
	_, _ = rand.Read(h.salt) // It never fails.
	return h
}

func parseHash(encoded string) (passwordHash, error) {
	invalid := errors.New("invalid password hash")
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return passwordHash{}, invalid
	}
	var h passwordHash
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &h.memory, &h.time, &h.threads); err != nil {
		return passwordHash{}, invalid
	}
	var saltErr, keyErr error
	h.salt, saltErr = base64.RawStdEncoding.Strict().DecodeString(parts[4])
	h.key, keyErr = base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if saltErr != nil || keyErr != nil || h.time < 1 || h.threads < 1 || h.memory > maxMemory ||
		len(h.key) < 16 || len(h.key) > 64 {
		return passwordHash{}, invalid
	}
	return h, nil
}

// derive computes the key of the password with the parameters of h.
func (h passwordHash) derive(ctx context.Context, password string, length uint32) ([]byte, error) {
	if err := takeHashSlot(ctx); err != nil {
		return nil, err
	}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(password), h.salt, h.time, h.memory, h.threads, length), nil
}

// HashPassword returns the argon2id hash of the password as a PHC string.
func HashPassword(ctx context.Context, password string) (string, error) {
	h := newHash()
	key, err := h.derive(ctx, password, keyBytes)
	if err != nil {
		return "", err
	}
	h.key = key
	return h.String(), nil
}

// CheckPassword tells if the password belongs to the hash. rehash is true if
// the password is right but the hash has old parameters.
//
// An empty encoded means that there is no such user or no password. The check
// then takes the same time and fails.
func CheckPassword(ctx context.Context, encoded, password string) (ok, rehash bool, err error) {
	dummy := encoded == ""
	var h passwordHash
	if dummy {
		h = newHash()
		h.key = make([]byte, keyBytes)
	} else if h, err = parseHash(encoded); err != nil {
		return false, false, err
	}
	key, err := h.derive(ctx, password, uint32(len(h.key))) //nolint:gosec // parseHash limits the length.
	if err != nil {
		return false, false, err
	}
	if subtle.ConstantTimeCompare(key, h.key) != 1 || dummy {
		return false, false, nil
	}
	old := h.memory != argonMemory || h.time != argonTime || h.threads != argonThreads ||
		len(h.salt) != saltBytes || len(h.key) != keyBytes
	return true, old, nil
}
