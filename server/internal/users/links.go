package users

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

// NewSetupLink makes a link that creates the deployment admin. It returns an
// empty link if there is a deployment admin. Older links stay valid, because
// two servers can start at the same time.
func NewSetupLink(ctx context.Context, database *db.DB, publicURL *url.URL) (string, error) {
	token, hash := auth.NewToken()
	var link string
	err := database.InDeployment(ctx, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		required, err := setupRequired(ctx, q)
		if err != nil || !required {
			return err
		}
		now := time.Now()
		if err := q.DeleteExpiredInvites(ctx, platformdb.DeleteExpiredInvitesParams{Now: now}); err != nil {
			return err
		}
		_, err = q.InsertInvite(ctx, platformdb.InsertInviteParams{
			Purpose: purposeSetup, TokenHash: hash, CreatedAt: now, ExpiresAt: now.Add(linkLifetime),
		})
		link = auth.Link(publicURL, "/setup", token)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("make the setup link: %w", err)
	}
	return link, nil
}

// NewAdminResetLink makes a password reset link for the deployment admin. It
// replaces older ones.
func NewAdminResetLink(ctx context.Context, database *db.DB, publicURL *url.URL) (string, error) {
	token, hash := auth.NewToken()
	err := database.InDeployment(ctx, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		admin, err := q.GetDeploymentAdmin(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("there is no deployment admin yet: start the server and open the setup link of its log")
		}
		if err != nil {
			return err
		}
		if _, err := insertPasswordReset(ctx, q, nil, admin.ID, nil, hash); err != nil {
			return err
		}
		return db.AddAuditEvent(ctx, tx, nil, "user.password_reset_created", userDetails(admin))
	})
	if err != nil {
		return "", fmt.Errorf("make the reset link: %w", err)
	}
	return auth.Link(publicURL, "/admin/reset", token), nil
}

// insertPasswordReset replaces the reset links of the user with a new one.
func insertPasswordReset(
	ctx context.Context, q *platformdb.Queries, tenantID *uuid.UUID, userID uuid.UUID, createdBy *uuid.UUID, hash []byte,
) (expires time.Time, err error) {
	err = q.DeletePasswordResets(ctx, platformdb.DeletePasswordResetsParams{UserID: &userID, TenantID: tenantID})
	if err != nil {
		return expires, err
	}
	now := time.Now()
	expires = now.Add(resetLifetime)
	_, err = q.InsertInvite(ctx, platformdb.InsertInviteParams{
		Purpose: purposePasswordReset, TenantID: tenantID, UserID: &userID, TokenHash: hash,
		CreatedBy: createdBy, CreatedAt: now, ExpiresAt: expires,
	})
	return expires, err
}
