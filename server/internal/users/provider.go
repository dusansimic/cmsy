package users

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/idp"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// providerService is for the deployment admin, who names a tenant.
type providerService struct{ *service }

var presets = map[cmsyv1.ProviderPreset]string{
	cmsyv1.ProviderPreset_PROVIDER_PRESET_AUTHENTIK: idp.PresetAuthentik,
	cmsyv1.ProviderPreset_PROVIDER_PRESET_KEYCLOAK:  idp.PresetKeycloak,
	cmsyv1.ProviderPreset_PROVIDER_PRESET_GOOGLE:    idp.PresetGoogle,
	cmsyv1.ProviderPreset_PROVIDER_PRESET_OIDC:      idp.PresetOIDC,
}

func (s providerService) GetProvider(ctx context.Context, _ *cmsyv1.GetProviderRequest) (*cmsyv1.GetProviderResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.GetProviderResponse{CallbackUrl: s.callbackURL(tenant)}
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		row, err := platformdb.New(tx).GetProvider(ctx, tenant.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil {
			res.Settings = providerSettings(row)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s providerService) SaveProvider(ctx context.Context, req *cmsyv1.SaveProviderRequest) (*cmsyv1.SaveProviderResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	settings, err := idp.Normalize(idp.Settings{
		Preset:      presets[req.GetPreset()],
		Address:     req.GetAddress(),
		Application: req.GetApplication(),
		Issuer:      req.GetIssuer(),
	})
	if err != nil {
		return nil, rpcerr.Invalid(err.Error())
	}
	domains, err := idp.Domains(req.GetAllowedDomains())
	if err != nil {
		return nil, rpcerr.Invalid(err.Error())
	}
	clientID := strings.TrimSpace(req.GetClientId())
	if clientID == "" || strings.ContainsRune(clientID+req.GetButtonLabel(), 0) {
		return nil, rpcerr.Invalid("the client ID or the button label is wrong")
	}
	params := platformdb.SaveProviderParams{
		TenantID:       tenant.ID,
		Preset:         settings.Preset,
		Address:        settings.Address,
		Application:    settings.Application,
		Issuer:         settings.Issuer,
		ClientID:       clientID,
		ButtonLabel:    strings.TrimSpace(req.GetButtonLabel()),
		TrustEmails:    req.GetTrustEmails(),
		AllowedDomains: domains,
		Enabled:        req.GetEnabled(),
	}

	var row platformdb.PlatformIdp
	var removed int64
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		if err := q.LockProvider(ctx, tenant.ID); err != nil {
			return err
		}
		old, err := q.GetProvider(ctx, tenant.ID)
		found := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		issuerChanged := found && old.Issuer != params.Issuer
		switch {
		case req.GetClientSecret() != "":
			params.ClientSecret = s.secrets.Seal(tenant.ID, []byte(req.GetClientSecret()))
		case !found:
			return rpcerr.Invalid("enter the client secret")
		case issuerChanged:
			// Else the saved secret would go to another server.
			return rpcerr.Invalid("the issuer changed, enter the client secret again")
		default:
			params.ClientSecret = old.ClientSecret
		}
		params.UpdatedAt = time.Now()
		if row, err = q.SaveProvider(ctx, params); err != nil {
			return err
		}
		if issuerChanged {
			// A "sub" of another issuer can be another person.
			if removed, err = q.DeleteIdentities(ctx, tenant.ID); err != nil {
				return err
			}
			if err := q.DeleteAttempts(ctx, tenant.ID); err != nil {
				return err
			}
		}
		changed := changedSettings(old, row, req.GetClientSecret() != "")
		details := map[string]string{"changed": strings.Join(changed, ", ")}
		if issuerChanged {
			details["removed_connections"] = strconv.FormatInt(removed, 10)
			if err := removeAccessRequests(ctx, tx, tenant.ID); err != nil {
				return err
			}
		}
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "provider.saved", details)
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.SaveProviderResponse{
		Settings:           providerSettings(row),
		CallbackUrl:        s.callbackURL(tenant),
		RemovedConnections: int32(removed), //nolint:gosec // At most the number of users of a tenant.
	}, nil
}

// removeAccessRequests deletes the users who wait for approval. Their only way
// in was the old provider, and their email would block a new request.
func removeAccessRequests(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	users, err := platformdb.New(tx).DeletePendingUsers(ctx, &tenantID)
	if err != nil {
		return err
	}
	for _, user := range users {
		err := db.AddAuditEvent(ctx, tx, &tenantID, "user.access_request_removed", userDetails(user))
		if err != nil {
			return err
		}
	}
	return nil
}

// changedSettings names what changed, never a value.
func changedSettings(old, row platformdb.PlatformIdp, secret bool) []string {
	var changed []string
	for _, field := range []struct {
		name    string
		changed bool
	}{
		{"preset", old.Preset != row.Preset},
		{"address", old.Address != row.Address},
		{"application", old.Application != row.Application},
		{"issuer", old.Issuer != row.Issuer},
		{"client_id", old.ClientID != row.ClientID},
		{"client_secret", secret},
		{"button_label", old.ButtonLabel != row.ButtonLabel},
		{"trust_emails", old.TrustEmails != row.TrustEmails},
		{"allowed_domains", !slices.Equal(old.AllowedDomains, row.AllowedDomains)},
		{"enabled", old.Enabled != row.Enabled},
	} {
		if field.changed {
			changed = append(changed, field.name)
		}
	}
	return changed
}

func (s providerService) DeleteProvider(ctx context.Context, _ *cmsyv1.DeleteProviderRequest) (*cmsyv1.DeleteProviderResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		if err := q.LockProvider(ctx, tenant.ID); err != nil {
			return err
		}
		removed, err := q.DeleteIdentities(ctx, tenant.ID)
		if err != nil {
			return err
		}
		n, err := q.DeleteProvider(ctx, tenant.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return rpcerr.NotFound("provider")
		}
		if err := removeAccessRequests(ctx, tx, tenant.ID); err != nil {
			return err
		}
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "provider.deleted",
			map[string]string{"removed_connections": strconv.FormatInt(removed, 10)})
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteProviderResponse{}, nil
}

func (s providerService) StartProviderTest(ctx context.Context, _ *cmsyv1.StartProviderTestRequest) (*cmsyv1.StartProviderTestResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	// The callback reads the tenant with its own role.
	if !tenant.Online {
		return nil, db.ErrTenantOffline
	}
	var row platformdb.PlatformIdp
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		row, err = platformdb.New(tx).GetProvider(ctx, tenant.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("provider")
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	a := attempt{purpose: purposeTest, testID: new(uuid.NewV7())}
	// Not the cache: the admin can have changed something at the provider.
	provider, err := s.providers.Discover(ctx, row.ID, row.UpdatedAt, row.Issuer)
	if failure, ok := errors.AsType[*idp.Error](err); ok {
		logProviderError(ctx, tenant, failure)
		if a.result, err = testResult(failure.Problem); err != nil {
			return nil, err
		}
		if _, err := s.insertAttempt(ctx, call, tenant, row, a); err != nil {
			return nil, err
		}
		return &cmsyv1.StartProviderTestResponse{Url: s.testPage(*a.testID), TestId: a.testID.String()}, nil
	}
	if err != nil {
		return nil, err
	}
	url, err := s.startAttempt(ctx, call, tenant, row, provider, a)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.StartProviderTestResponse{Url: url, TestId: a.testID.String()}, nil
}

func (s providerService) GetProviderTest(ctx context.Context, req *cmsyv1.GetProviderTestRequest) (*cmsyv1.GetProviderTestResponse, error) {
	call := auth.CallFrom(ctx)
	id, err := uuid.Parse(req.GetTestId())
	if err != nil {
		return nil, rpcerr.NotFound("test")
	}
	var row platformdb.GetTestAttemptRow
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		row, err = platformdb.New(tx).GetTestAttempt(ctx,
			platformdb.GetTestAttemptParams{TestID: &id, Now: time.Now()})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && call.Tenant != nil && call.Tenant.ID != row.TenantID) {
			return rpcerr.NotFound("test")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.GetProviderTestResponse{State: cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_WAITING}
	if row.TestResult != nil {
		if err := protojson.Unmarshal(row.TestResult, res); err != nil {
			return nil, connect.NewError(connect.CodeInternal, "the test result is damaged")
		}
	}
	res.TenantSlug = row.TenantSlug
	return res, nil
}

// testPage is the address of the web page that shows a test result.
func (s *service) testPage(id uuid.UUID) string {
	return s.publicURL.Scheme + "://" + s.publicURL.Host + testPath(id)
}

func testPath(id uuid.UUID) string {
	return "/admin/provider-test?id=" + id.String()
}

func providerSettings(row platformdb.PlatformIdp) *cmsyv1.ProviderSettings {
	settings := &cmsyv1.ProviderSettings{
		Address:         row.Address,
		Application:     row.Application,
		Issuer:          row.Issuer,
		ClientId:        row.ClientID,
		ClientSecretSet: len(row.ClientSecret) > 0,
		ButtonLabel:     row.ButtonLabel,
		TrustEmails:     row.TrustEmails,
		AllowedDomains:  row.AllowedDomains,
		Enabled:         row.Enabled,
	}
	for preset, name := range presets {
		if name == row.Preset {
			settings.Preset = preset
		}
	}
	return settings
}

// buttonLabel is the label of the login button.
func buttonLabel(row platformdb.PlatformIdp) string {
	if row.ButtonLabel != "" {
		return row.ButtonLabel
	}
	switch row.Preset {
	case idp.PresetAuthentik:
		return "authentik"
	case idp.PresetKeycloak:
		return "Keycloak"
	case idp.PresetGoogle:
		return "Google"
	default:
		return "SSO"
	}
}
