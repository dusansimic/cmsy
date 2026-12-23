//go:build integration

package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

func open(t *testing.T, s *Storage, key string, offset int64) string {
	t.Helper()
	r, err := s.Open(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := r.Seek(offset, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func keys(t *testing.T, s *Storage, prefix string) []string {
	t.Helper()
	var out []string
	err := s.List(t.Context(), prefix, func(o Object) error {
		if o.Modified.IsZero() || time.Since(o.Modified) > time.Hour {
			t.Errorf("%s: modified %v", o.Key, o.Modified)
		}
		out = append(out, o.Key)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

type broken struct{ left int }

func (b *broken) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errors.New("the client is gone")
	}
	n := min(len(p), b.left)
	b.left -= n
	return n, nil
}

func unfinished(t *testing.T, s *Storage) []string {
	t.Helper()
	var out []string
	for u := range s.client.ListIncompleteUploads(t.Context(), s.bucket, "", true) {
		if u.Err != nil {
			t.Fatal(u.Err)
		}
		out = append(out, u.Key)
	}
	return out
}

func TestObjects(t *testing.T) {
	for server, start := range servers() {
		t.Run(server, func(t *testing.T) {
			ctx := t.Context()
			s, err := Open(ctx, start(t))
			if err != nil {
				t.Fatal(err)
			}
			put := func(key string, body []byte) {
				t.Helper()
				if err := s.Put(ctx, key, bytes.NewReader(body), int64(len(body)), "text/plain"); err != nil {
					t.Fatal(err)
				}
			}
			put("a/1/file", []byte("0123456789"))
			// More than one part.
			large := bytes.Repeat([]byte("cmsy"), partSize/4+1000)
			if err := s.Put(ctx, "a/2/large", io.MultiReader(bytes.NewReader(large)), int64(len(large)),
				"text/plain"); err != nil {
				t.Fatal(err)
			}
			put("ab/file", []byte("other"))

			if got := open(t, s, "a/1/file", 0); got != "0123456789" {
				t.Errorf("content = %q", got)
			}
			if got := open(t, s, "a/1/file", 7); got != "789" {
				t.Errorf("part = %q", got)
			}
			if got := open(t, s, "a/2/large", partSize); got != string(large[partSize:]) {
				t.Errorf("the large file differs, %d bytes", len(got))
			}
			info, err := s.Stat(ctx, "a/1/file")
			if err != nil || info.Size != 10 || info.ETag == "" {
				t.Errorf("Stat = %+v, %v", info, err)
			}
			for _, key := range []string{"a/1/none", "a"} {
				if _, err := s.Open(ctx, key); !errors.Is(err, ErrNotFound) {
					t.Errorf("open %q: %v", key, err)
				}
			}
			if got := keys(t, s, "a/"); !slices.Equal(got, []string{"a/1/file", "a/2/large"}) {
				t.Errorf("keys = %v", got)
			}

			// A read that fails leaves nothing, also not the parts.
			size := int64(2 * partSize)
			err = s.Put(ctx, "a/3/broken", &broken{left: partSize + 100}, size, "text/plain")
			if err == nil {
				t.Fatal("a broken upload worked")
			}
			if _, err := s.Stat(ctx, "a/3/broken"); !errors.Is(err, ErrNotFound) {
				t.Errorf("the broken file: %v", err)
			}
			if got := unfinished(t, s); len(got) != 0 {
				t.Errorf("unfinished uploads = %v", got)
			}

			// An upload that the server did not stop, as after a crash.
			core := minio.Core{Client: s.client}
			id, err := core.NewMultipartUpload(ctx, s.bucket, "a/4/unfinished", minio.PutObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := core.PutObjectPart(ctx, s.bucket, "a/4/unfinished", id, 1, strings.NewReader("part"), 4,
				minio.PutObjectPartOptions{}); err != nil {
				t.Fatal(err)
			}
			ours := func(key string) bool { return key == "a/4/unfinished" }
			if n, err := s.AbortUploads(ctx, time.Now().Add(-time.Hour), ours); err != nil || n != 0 {
				t.Errorf("a new upload was stopped: %d, %v", n, err)
			}
			other := func(string) bool { return false }
			if n, err := s.AbortUploads(ctx, time.Now().Add(time.Hour), other); err != nil || n != 0 {
				t.Errorf("an upload of somebody else was stopped: %d, %v", n, err)
			}
			if n, err := s.AbortUploads(ctx, time.Now().Add(time.Hour), ours); err != nil || n != 1 {
				t.Errorf("AbortUploads = %d, %v", n, err)
			}
			if got := unfinished(t, s); len(got) != 0 {
				t.Errorf("unfinished uploads = %v", got)
			}

			for _, folder := range []string{"", "/", "a", "/a/"} {
				if err := s.DeleteFolder(ctx, folder); err == nil {
					t.Errorf("DeleteFolder(%q) worked", folder)
				}
			}
			if err := s.DeleteFolder(context.WithoutCancel(ctx), "a/"); err != nil {
				t.Fatal(err)
			}
			if got := keys(t, s, ""); !slices.Equal(got, []string{"ab/file"}) {
				t.Errorf("keys after DeleteFolder = %v", got)
			}
			// Both are no error.
			if err := s.Delete(ctx, "ab/file"); err != nil {
				t.Fatal(err)
			}
			if err := s.Delete(ctx, "ab/file"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
