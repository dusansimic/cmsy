// Package storage keeps files in an S3 bucket.
package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/dusansimic/cmsy/server/internal/config"
	"github.com/dusansimic/cmsy/server/internal/retry"
)

// Storage is one bucket on an S3 server.
type Storage struct {
	client *minio.Client
	bucket string
	region string
}

// Open connects to the S3 server and creates the bucket if it does not exist.
// It waits a limited time for the server to start.
func Open(ctx context.Context, cfg config.S3) (*Storage, error) {
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       cfg.Secure,
		Region:       cfg.Region,
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, fmt.Errorf("create the S3 client: %w", err)
	}
	s := &Storage{client: client, bucket: cfg.Bucket, region: cfg.Region}
	if err := retry.Do(ctx, "S3", s.ensureBucket); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Storage) ensureBucket(ctx context.Context) error {
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return classify(fmt.Errorf("look for the bucket %q: %w", s.bucket, err))
	}
	if exists {
		return nil
	}
	err = s.client.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{Region: s.region})
	// Another server can create the bucket at the same time.
	if err == nil || minio.ToErrorResponse(err).Code == minio.BucketAlreadyOwnedByYou {
		return nil
	}
	return classify(fmt.Errorf("create the bucket %q: %w", s.bucket, err))
}

// classify stops the retries for errors that only the administrator can repair.
func classify(err error) error {
	switch minio.ToErrorResponse(errors.Unwrap(err)).Code {
	case minio.AccessDenied, "InvalidAccessKeyId", "SignatureDoesNotMatch":
		return retry.Permanent(fmt.Errorf(
			"%w (check S3_ACCESS_KEY, S3_SECRET_KEY and S3_REGION, or create the bucket by hand and give the key access to it)", err))
	case "InvalidBucketName":
		return retry.Permanent(fmt.Errorf("%w (check S3_BUCKET)", err))
	}
	return err
}

// Check reports whether the bucket is available.
func (s *Storage) Check(ctx context.Context) error {
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("look for the bucket %q: %w", s.bucket, err)
	}
	if !exists {
		return fmt.Errorf("the bucket %q does not exist", s.bucket)
	}
	return nil
}
