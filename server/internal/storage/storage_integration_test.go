//go:build integration

package storage

import (
	"io"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"

	"github.com/dusansimic/cmsy/server/internal/config"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func servers() map[string]func(testing.TB) config.S3 {
	return map[string]func(testing.TB) config.S3{
		"versitygw": testenv.VersityGW,
		"garage":    testenv.Garage,
	}
}

func TestOpenCreatesTheBucket(t *testing.T) {
	for server, start := range servers() {
		t.Run(server, func(t *testing.T) {
			cfg := start(t)
			s, err := Open(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Check(t.Context()); err != nil {
				t.Errorf("Check: %v", err)
			}
			// The second start finds the bucket.
			if _, err := Open(t.Context(), cfg); err != nil {
				t.Errorf("second Open: %v", err)
			}

			if err := s.client.RemoveBucket(t.Context(), cfg.Bucket); err != nil {
				t.Fatal(err)
			}
			if err := s.Check(t.Context()); err == nil {
				t.Error("Check passed without a bucket")
			}
		})
	}
}

func TestPutGetDelete(t *testing.T) {
	for server, start := range servers() {
		t.Run(server, func(t *testing.T) {
			s, err := Open(t.Context(), start(t))
			if err != nil {
				t.Fatal(err)
			}
			const key, content = "tenant/file.txt", "hello"
			ctx := t.Context()

			_, err = s.client.PutObject(ctx, s.bucket, key, strings.NewReader(content), int64(len(content)),
				minio.PutObjectOptions{ContentType: "text/plain"})
			if err != nil {
				t.Fatal(err)
			}
			object, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := object.Close(); err != nil {
					t.Error(err)
				}
			}()
			got, err := io.ReadAll(object)
			if err != nil || string(got) != content {
				t.Fatalf("read %q, %v", got, err)
			}

			if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
				t.Fatal(err)
			}
			_, err = s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
			if minio.ToErrorResponse(err).Code != minio.NoSuchKey {
				t.Errorf("after delete: %v", err)
			}
		})
	}
}

func TestOpenWithAWrongKey(t *testing.T) {
	for server, start := range servers() {
		t.Run(server, func(t *testing.T) {
			cfg := start(t)
			cfg.SecretKey = "wrong-secret-key-wrong-secret-key"
			_, err := Open(t.Context(), cfg)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), cfg.Bucket) || strings.Contains(err.Error(), cfg.SecretKey) {
				t.Errorf("message: %v", err)
			}
		})
	}
}
