//go:build integration

package server

import (
	"slices"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// The callers of the rights table. Each call of a tenant is for the tenant "a".
const (
	nobody     = "nobody"
	writer     = "writer"
	editor     = "editor"
	admin      = "admin"
	otherAdmin = "admin of another tenant"
	disabled   = "disabled user"
	deployment = "deployment admin"
)

var (
	editors        = []string{editor, admin}
	tenantAdmins   = []string{admin}
	everybody      = []string{nobody, writer, editor, admin, otherAdmin, disabled, deployment}
	signedInUsers  = []string{writer, editor, admin, deployment}
	tenantMembers  = []string{writer, editor, admin}
	admins         = []string{admin, deployment}
	deploymentOnly = []string{deployment}
)

// rights says who can call each method. A new method needs a row here.
var rights = map[string][]string{
	"/cmsy.v1.SystemService/GetInfo":            everybody,
	"/cmsy.v1.SetupService/GetSetupState":       everybody,
	"/cmsy.v1.SetupService/CompleteSetup":       everybody,
	"/cmsy.v1.AuthService/GetLoginPage":         everybody,
	"/cmsy.v1.AuthService/Login":                everybody,
	"/cmsy.v1.AuthService/Logout":               everybody,
	"/cmsy.v1.AuthService/GetInvite":            everybody,
	"/cmsy.v1.AuthService/AcceptInvite":         everybody,
	"/cmsy.v1.AuthService/ResetPassword":        everybody,
	"/cmsy.v1.AuthService/StartProviderLogin":   everybody,
	"/cmsy.v1.ProfileService/GetMe":             signedInUsers,
	"/cmsy.v1.ProfileService/UpdateName":        signedInUsers,
	"/cmsy.v1.ProfileService/ChangePassword":    signedInUsers,
	"/cmsy.v1.ProfileService/ListMySessions":    signedInUsers,
	"/cmsy.v1.ProfileService/EndMySession":      signedInUsers,
	"/cmsy.v1.ProfileService/StartProviderLink": tenantMembers,
	"/cmsy.v1.ProfileService/UnlinkProvider":    tenantMembers,

	"/cmsy.v1.ProfileService/EndMyOtherSessions": signedInUsers,

	"/cmsy.v1.UserService/ListUsers":           admins,
	"/cmsy.v1.UserService/InviteUser":          admins,
	"/cmsy.v1.UserService/ListInvites":         admins,
	"/cmsy.v1.UserService/RevokeInvite":        admins,
	"/cmsy.v1.UserService/ApproveUser":         admins,
	"/cmsy.v1.UserService/RejectUser":          admins,
	"/cmsy.v1.UserService/DisableUser":         admins,
	"/cmsy.v1.UserService/EnableUser":          admins,
	"/cmsy.v1.UserService/ChangeUserRole":      admins,
	"/cmsy.v1.UserService/CreatePasswordReset": admins,
	"/cmsy.v1.UserService/ListUserSessions":    admins,
	"/cmsy.v1.UserService/EndUserSession":      admins,
	"/cmsy.v1.UserService/EndUserSessions":     admins,
	// The deployment admin reads only the log of the deployment, without a
	// tenant. TestAuditLogAndNoSecrets calls that.
	"/cmsy.v1.AuditService/ListAuditEvents": tenantAdmins,

	"/cmsy.v1.TenantService/ListTenants":      deploymentOnly,
	"/cmsy.v1.TenantService/CreateTenant":     deploymentOnly,
	"/cmsy.v1.TenantService/UpdateTenant":     deploymentOnly,
	"/cmsy.v1.TenantService/DeleteTenant":     deploymentOnly,
	"/cmsy.v1.TenantService/ListWaitingUsers": deploymentOnly,
	"/cmsy.v1.TenantService/SetTenantLimits":  deploymentOnly,

	"/cmsy.v1.SchemaService/ListContentTypes":   tenantMembers,
	"/cmsy.v1.SchemaService/PlanChange":         editors,
	"/cmsy.v1.SchemaService/ApplyChange":        editors,
	"/cmsy.v1.SchemaService/PlanTypeDeletion":   tenantAdmins,
	"/cmsy.v1.SchemaService/DeleteContentType":  tenantAdmins,
	"/cmsy.v1.LocaleService/ListLocales":        tenantMembers,
	"/cmsy.v1.LocaleService/AddLocale":          editors,
	"/cmsy.v1.LocaleService/UpdateLocale":       editors,
	"/cmsy.v1.LocaleService/SetDefaultLocale":   editors,
	"/cmsy.v1.LocaleService/PlanLocaleDeletion": tenantAdmins,
	"/cmsy.v1.LocaleService/DeleteLocale":       tenantAdmins,
	"/cmsy.v1.EntryService/ListEntries":         tenantMembers,
	"/cmsy.v1.EntryService/GetEntry":            tenantMembers,
	"/cmsy.v1.EntryService/CreateEntry":         tenantMembers,
	"/cmsy.v1.EntryService/SaveEntry":           tenantMembers,
	// A writer can delete only an entry that was never published.
	"/cmsy.v1.EntryService/DeleteEntry":     tenantMembers,
	"/cmsy.v1.EntryService/ListEntryUses":   tenantMembers,
	"/cmsy.v1.EntryService/CheckEntry":      tenantMembers,
	"/cmsy.v1.EntryService/PublishEntry":    editors,
	"/cmsy.v1.EntryService/UnpublishEntry":  editors,
	"/cmsy.v1.EntryService/SetReady":        tenantMembers,
	"/cmsy.v1.EntryService/SendBack":        editors,
	"/cmsy.v1.EntryService/ListReady":       editors,
	"/cmsy.v1.EntryService/ListSentBack":    tenantMembers,
	"/cmsy.v1.EntryService/GetReviewCounts": tenantMembers,
	// A writer can change and delete only an own upload that no entry uses.
	"/cmsy.v1.AssetService/ListAssets":           tenantMembers,
	"/cmsy.v1.AssetService/GetAsset":             tenantMembers,
	"/cmsy.v1.AssetService/UpdateAsset":          tenantMembers,
	"/cmsy.v1.AssetService/DeleteAsset":          tenantMembers,
	"/cmsy.v1.AssetService/ListAssetUses":        tenantMembers,
	"/cmsy.v1.ProviderService/GetProvider":       deploymentOnly,
	"/cmsy.v1.ProviderService/SaveProvider":      deploymentOnly,
	"/cmsy.v1.ProviderService/DeleteProvider":    deploymentOnly,
	"/cmsy.v1.ProviderService/StartProviderTest": deploymentOnly,
	"/cmsy.v1.ProviderService/GetProviderTest":   deploymentOnly,

	"/cmsy.v1.ApiTokenService/ListApiTokens":       tenantAdmins,
	"/cmsy.v1.ApiTokenService/CreateApiToken":      tenantAdmins,
	"/cmsy.v1.ApiTokenService/DeleteApiToken":      tenantAdmins,
	"/cmsy.v1.WebhookService/ListWebhooks":         tenantAdmins,
	"/cmsy.v1.WebhookService/CreateWebhook":        tenantAdmins,
	"/cmsy.v1.WebhookService/UpdateWebhook":        tenantAdmins,
	"/cmsy.v1.WebhookService/ReplaceWebhookSecret": tenantAdmins,
	"/cmsy.v1.WebhookService/DeleteWebhook":        tenantAdmins,
	"/cmsy.v1.WebhookService/SendTestWebhook":      tenantAdmins,
	"/cmsy.v1.WebhookService/ListDeliveries":       tenantAdmins,
	"/cmsy.v1.WebhookService/SendAgain":            tenantAdmins,
}

func newMessage(t *testing.T, descriptor protoreflect.MessageDescriptor) any {
	t.Helper()
	kind, err := protoregistry.GlobalTypes.FindMessageByName(descriptor.FullName())
	must(t, err)
	return kind.New().Interface()
}

// Each method is called by each caller with an empty request. Who passes the
// access check gets an answer or an error of a later step.
func TestRightsOfEveryMethod(t *testing.T) {
	a := newApp(t)
	root := a.admin(t)
	a.tenant(t, root, "a")
	a.tenant(t, root, "b")
	off := a.member(t, root, "a", cmsyv1.Role_ROLE_WRITER)
	// Set the status directly, so that the session row stays.
	a.exec(t, "UPDATE platform.users SET status = 'disabled' WHERE id = $1", off.id)

	callers := map[string]*browser{
		nobody:     a.browser(t, "a"),
		writer:     a.member(t, root, "a", cmsyv1.Role_ROLE_WRITER).browser,
		editor:     a.member(t, root, "a", cmsyv1.Role_ROLE_EDITOR).browser,
		admin:      a.member(t, root, "a", cmsyv1.Role_ROLE_ADMIN).browser,
		otherAdmin: a.member(t, root, "b", cmsyv1.Role_ROLE_ADMIN).on("a"),
		disabled:   off.browser,
		deployment: root.on("a"),
	}

	specs := registered(t)
	for procedure := range rights {
		if _, ok := specs[procedure]; !ok {
			t.Errorf("the table has %s, but the server does not", procedure)
		}
	}
	var procedures []string
	for procedure := range specs {
		if _, ok := rights[procedure]; !ok {
			t.Errorf("%s is not in the rights table", procedure)
			continue
		}
		procedures = append(procedures, procedure)
	}
	slices.Sort(procedures)
	// Logout ends the session of the caller, so it is last.
	const logout = "/cmsy.v1.AuthService/Logout"
	procedures = append(slices.DeleteFunc(procedures, func(p string) bool { return p == logout }), logout)

	for _, procedure := range procedures {
		spec := specs[procedure]
		method, ok := spec.Schema.(protoreflect.MethodDescriptor)
		if !ok {
			t.Fatalf("%s has no descriptor", procedure)
		}
		for _, caller := range everybody {
			err := callers[caller].rpc.CallUnary(t.Context(), spec,
				newMessage(t, method.Input()), newMessage(t, method.Output()))
			code := connect.Code(0)
			if err != nil {
				code = connect.CodeOf(err)
			}
			allowed := code != connect.CodeUnauthenticated && code != connect.CodePermissionDenied
			if want := slices.Contains(rights[procedure], caller); allowed != want {
				t.Errorf("%s as %s: allowed %v, want %v (%v)", procedure, caller, allowed, want, err)
			}
			if code == connect.CodeInternal || code == connect.CodeUnknown {
				t.Errorf("%s as %s: %v", procedure, caller, err)
			}
		}
	}
}
