package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
)

func TestPassword(t *testing.T) {
	ctx := t.Context()
	const password = "correct horse battery"
	first, err := HashPassword(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "$argon2id$v=19$m=19456,t=2,p=1$") || first == second {
		t.Errorf("hashes = %q, %q", first, second)
	}
	for name, tt := range map[string]struct {
		hash, password string
		ok             bool
	}{
		"right":   {first, password, true},
		"wrong":   {first, password + "!", false},
		"no user": {"", password, false},
	} {
		ok, rehash, err := CheckPassword(ctx, tt.hash, tt.password)
		if err != nil || ok != tt.ok || rehash {
			t.Errorf("%s: ok %v, rehash %v, %v", name, ok, rehash, err)
		}
	}
}

func TestPasswordWithOldParameters(t *testing.T) {
	ctx := t.Context()
	old := newHash()
	old.memory, old.time = 8*1024, 1
	key, err := old.derive(ctx, "an old password", keyBytes)
	if err != nil {
		t.Fatal(err)
	}
	old.key = key
	if ok, rehash, err := CheckPassword(ctx, old.String(), "an old password"); !ok || !rehash || err != nil {
		t.Errorf("right: ok %v, rehash %v, %v", ok, rehash, err)
	}
	if ok, rehash, err := CheckPassword(ctx, old.String(), "a new password"); ok || rehash || err != nil {
		t.Errorf("wrong: ok %v, rehash %v, %v", ok, rehash, err)
	}
}

func TestDamagedPasswordHash(t *testing.T) {
	for _, hash := range []string{
		"plain",
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=19456,t=0,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=19456,t=2,p=0$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=999999999,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$",
		"$argon2id$v=19$m=19456,t=2,p=1$***$a2V5a2V5a2V5a2V5a2V5a2V5",
	} {
		if ok, _, err := CheckPassword(t.Context(), hash, "password"); ok || err == nil {
			t.Errorf("%q: ok %v, %v", hash, ok, err)
		}
	}
}

// A flood of logins must not make a long queue: it would make each login slow.
func TestPasswordQueueIsLimited(t *testing.T) {
	for range parallelHashes {
		hashSlots <- struct{}{}
	}
	defer func() {
		for range parallelHashes {
			<-hashSlots
		}
	}()
	const requests = 1000
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results := make(chan error)
	for range requests {
		go func() {
			_, _, err := CheckPassword(ctx, "", "password")
			results <- err
		}()
	}
	refused := 0
	for i := range requests {
		err := <-results
		if connect.CodeOf(err) == connect.CodeUnavailable {
			refused++
		}
		// The others wait until the requests end.
		if i == requests-maxWaiting-1 {
			cancel()
		}
	}
	if refused != requests-maxWaiting {
		t.Errorf("refused = %d, want %d", refused, requests-maxWaiting)
	}
}

func TestPasswordStopsWhenTheRequestEnds(t *testing.T) {
	for range parallelHashes {
		hashSlots <- struct{}{}
	}
	defer func() {
		for range parallelHashes {
			<-hashSlots
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := HashPassword(ctx, "password"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
