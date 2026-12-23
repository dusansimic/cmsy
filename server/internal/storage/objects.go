package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
)

// ErrNotFound means that there is no object with the key.
var ErrNotFound = errors.New("the object does not exist")

// Object is a stored file.
type Object struct {
	Key      string
	Size     int64
	ETag     string
	Modified time.Time
}

// partSize is the memory that one upload of a large file uses.
const partSize = 16 << 20

// Put stores size bytes of r. If it returns an error, there is no object, but
// parts of a large file can stay until AbortUploads removes them.
func (s *Storage) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	info, err := s.client.PutObject(ctx, s.bucket, key, r, size, minio.PutObjectOptions{
		ContentType: contentType, PartSize: partSize, NumThreads: 1,
	})
	if err != nil {
		return fmt.Errorf("store the file: %w", err)
	}
	if info.Size != size {
		return errors.Join(fmt.Errorf("store the file: %d bytes of %d", info.Size, size), s.Delete(ctx, key))
	}
	return nil
}

// Stat gives the facts of an object.
func (s *Storage) Stat(ctx context.Context, key string) (Object, error) {
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return Object{}, readError(err)
	}
	return Object{Key: key, Size: info.Size, ETag: info.ETag, Modified: info.LastModified}, nil
}

func readError(err error) error {
	if code := minio.ToErrorResponse(err).Code; code == minio.NoSuchKey {
		return ErrNotFound
	}
	return fmt.Errorf("read the file: %w", err)
}

// Reader reads an object. It asks the S3 server only for the part that is read,
// so it works for range requests.
type Reader struct {
	Object
	ctx     context.Context
	storage *Storage
	offset  int64
	body    io.ReadCloser
}

// Open opens an object for reading. Close the reader.
func (s *Storage) Open(ctx context.Context, key string) (*Reader, error) {
	object, err := s.Stat(ctx, key)
	if err != nil {
		return nil, err
	}
	return &Reader{Object: object, ctx: ctx, storage: s}, nil
}

// Read reads from the current position.
func (r *Reader) Read(p []byte) (int, error) {
	if r.offset >= r.Size {
		return 0, io.EOF
	}
	if r.body == nil {
		opts := minio.GetObjectOptions{}
		if r.offset > 0 {
			if err := opts.SetRange(r.offset, 0); err != nil {
				return 0, err
			}
		}
		body, _, _, err := minio.Core{Client: r.storage.client}.GetObject(r.ctx, r.storage.bucket, r.Key, opts)
		if err != nil {
			return 0, readError(err)
		}
		r.body = body
	}
	n, err := r.body.Read(p)
	r.offset += int64(n)
	if errors.Is(err, io.EOF) && r.offset < r.Size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// Seek sets the position of the next Read.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += r.offset
	case io.SeekEnd:
		offset += r.Size
	}
	if offset < 0 {
		return 0, errors.New("position before the start of the file")
	}
	if offset != r.offset {
		if err := r.Close(); err != nil {
			return 0, err
		}
		r.offset = offset
	}
	return offset, nil
}

// Close releases the connection.
func (r *Reader) Close() error {
	if r.body == nil {
		return nil
	}
	err := r.body.Close()
	r.body = nil
	return err
}

// Delete removes one object. An object that does not exist is not an error.
func (s *Storage) Delete(ctx context.Context, key string) error {
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("delete the file: %w", err)
	}
	return nil
}

// List calls fn with each object whose key starts with the prefix. It reads the
// list in pages. An error of fn stops it.
func (s *Storage) List(ctx context.Context, prefix string, fn func(Object) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for info := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if info.Err != nil {
			return fmt.Errorf("list the files: %w", info.Err)
		}
		object := Object{Key: info.Key, Size: info.Size, ETag: info.ETag, Modified: info.LastModified}
		if err := fn(object); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// DeleteFolder removes all objects of a folder. The folder is a key prefix that
// ends with "/". It is never the full bucket.
func (s *Storage) DeleteFolder(ctx context.Context, folder string) error {
	if len(folder) < 2 || !strings.HasSuffix(folder, "/") || strings.HasPrefix(folder, "/") {
		return fmt.Errorf("delete the files: %q is not a folder", folder)
	}
	return s.List(ctx, folder, func(o Object) error {
		// A server that ignores the prefix must not cost all files.
		if !strings.HasPrefix(o.Key, folder) {
			return fmt.Errorf("delete the files: the list of %q has another key", folder)
		}
		return s.Delete(ctx, o.Key)
	})
}

// AbortUploads stops the uploads of large files that started before the time and
// never ended, for the keys that ours accepts. It returns their number.
func (s *Storage) AbortUploads(ctx context.Context, before time.Time, ours func(key string) bool) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	core := minio.Core{Client: s.client}
	aborted := 0
	for upload := range s.client.ListIncompleteUploads(ctx, s.bucket, "", true) {
		if upload.Err != nil {
			return aborted, fmt.Errorf("list the unfinished uploads: %w", upload.Err)
		}
		if upload.Initiated.IsZero() || !upload.Initiated.Before(before) || !ours(upload.Key) {
			continue
		}
		err := core.AbortMultipartUpload(ctx, s.bucket, upload.Key, upload.UploadID)
		if err != nil && minio.ToErrorResponse(err).Code != minio.NoSuchUpload {
			return aborted, fmt.Errorf("abort an upload: %w", err)
		}
		aborted++
	}
	return aborted, ctx.Err()
}
