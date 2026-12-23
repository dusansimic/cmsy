package secret

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"uuid"
)

func box(t *testing.T, key byte, purpose string) *Box {
	t.Helper()
	b, err := New(bytes.Repeat([]byte{key}, keySize), purpose)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSealAndOpen(t *testing.T) {
	const text = "client secret of the provider"
	a, b := uuid.NewV7(), uuid.NewV7()
	sealed := box(t, 1, "test").Seal(a, []byte(text))
	if sealed[0] != version || bytes.Contains(sealed, []byte(text)) {
		t.Errorf("sealed = %x", sealed)
	}
	if bytes.Equal(sealed, box(t, 1, "test").Seal(a, []byte(text))) {
		t.Error("the nonce is not random")
	}
	got, err := box(t, 1, "test").Open(a, sealed)
	if err != nil || string(got) != text {
		t.Fatalf("open = %q, %v", got, err)
	}

	changed := slices.Clone(sealed)
	changed[len(changed)-1] ^= 1
	otherVersion := slices.Clone(sealed)
	otherVersion[0] = 2
	for name, open := range map[string]func() ([]byte, error){
		"wrong key":       func() ([]byte, error) { return box(t, 2, "test").Open(a, sealed) },
		"other purpose":   func() ([]byte, error) { return box(t, 1, "other").Open(a, sealed) },
		"other tenant":    func() ([]byte, error) { return box(t, 1, "test").Open(b, sealed) },
		"changed":         func() ([]byte, error) { return box(t, 1, "test").Open(a, changed) },
		"other version":   func() ([]byte, error) { return box(t, 1, "test").Open(a, otherVersion) },
		"cut":             func() ([]byte, error) { return box(t, 1, "test").Open(a, sealed[:5]) },
		"empty":           func() ([]byte, error) { return box(t, 1, "test").Open(a, nil) },
		"only the header": func() ([]byte, error) { return box(t, 1, "test").Open(a, sealed[:1]) },
	} {
		if got, err := open(); !errors.Is(err, ErrOpen) || got != nil {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

func TestKeySize(t *testing.T) {
	for _, size := range []int{0, 16, 31, 33} {
		if _, err := New(make([]byte, size), "test"); err == nil {
			t.Errorf("a key of %d bytes is accepted", size)
		}
	}
}
