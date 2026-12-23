// The removal of files. A wrong removal cannot be repaired, so each function
// checks the database first. No function takes the list of the storage as the
// list of files to remove: an older copy of the database does not know the newer
// files.

package media

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// RemoveDeletedAsset removes all files of a deleted asset.
func (l *Library) RemoveDeletedAsset(ctx context.Context, tenant db.Tenant, id uuid.UUID) error {
	err := l.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		exists, err := tenantdb.New(tx).AssetExists(ctx, id)
		if err != nil {
			return fmt.Errorf("find the asset: %w", err)
		}
		if exists {
			return fmt.Errorf("the asset %s exists, so its files stay", id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return l.storage.DeleteFolder(ctx, assetFolder(tenant.Key, id))
}

// RemoveTenantFiles removes all files of a tenant that does not exist.
func (l *Library) RemoveTenantFiles(ctx context.Context, key string) error {
	// Only a key of a tenant names a folder that can go away.
	if !db.ValidKey(key) {
		return fmt.Errorf("the key %q is wrong", key)
	}
	_, err := l.db.TenantByKey(ctx, key)
	if err == nil {
		return fmt.Errorf("the tenant %s exists, so its files stay", key)
	}
	if !errors.Is(err, db.ErrTenantNotFound) {
		return err
	}
	return l.storage.DeleteFolder(ctx, key+"/")
}

// RemoveAbandonedUploads removes the files of the uploads of a tenant that
// started before the time and did not end, for example because the server
// stopped. It returns their number.
func (l *Library) RemoveAbandonedUploads(ctx context.Context, tenant db.Tenant, before time.Time) (int, error) {
	var files []uuid.UUID
	err := l.db.InTenant(ctx, tenant, func(tx pgx.Tx) (err error) {
		files, err = tenantdb.New(tx).ListAbandonedUploads(ctx, before)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("list the uploads that did not end: %w", err)
	}
	removed := 0
	var errs []error
	for _, file := range files {
		done, err := l.removeAbandoned(ctx, tenant, file, before)
		if err != nil {
			errs = append(errs, err)
		}
		if done {
			removed++
		}
	}
	return removed, errors.Join(errs...)
}

// removeAbandoned removes the files of one upload and then its row. After an
// error the row stays for the next day.
func (l *Library) removeAbandoned(
	ctx context.Context, tenant db.Tenant, file uuid.UUID, before time.Time,
) (removed bool, err error) {
	err = l.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		q := tenantdb.New(tx)
		// The lock stays while the files go away, so a very slow upload cannot
		// add a version for them.
		asset, err := q.LockAbandonedUpload(ctx, tenantdb.LockAbandonedUploadParams{FileID: file, Before: before})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock the upload: %w", err)
		}
		used, err := q.FileHasVersion(ctx, file)
		if err != nil {
			return fmt.Errorf("find the version: %w", err)
		}
		if !used {
			if err := l.storage.DeleteFolder(ctx, fileFolder(tenant.Key, asset, file)); err != nil {
				return err
			}
			removed = true
		}
		_, err = q.DeletePendingUpload(ctx, file)
		return err
	})
	return removed && err == nil, err
}
