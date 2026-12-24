package server

import (
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/dusansimic/cmsy/server/internal/auth"
)

// registered returns the specs of all methods that the server has.
func registered(t *testing.T) map[string]connect.Spec {
	t.Helper()
	specs := map[string]connect.Spec{}
	rpc, _ := newRPCServer(handlerConfig{publicURL: &url.URL{Scheme: "https", Host: "cms.example.com"}})
	for spec := range rpc.Specs() {
		specs[spec.Procedure] = spec
	}
	return specs
}

func TestEveryMethodDeclaresItsAccess(t *testing.T) {
	specs := registered(t)

	declared := map[string]bool{}
	protoregistry.GlobalFiles.RangeFilesByPackage("cmsy.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				declared["/"+string(service.FullName())+"/"+string(service.Methods().Get(j).Name())] = true
			}
		}
		return true
	})
	for procedure := range declared {
		if _, ok := specs[procedure]; !ok {
			t.Errorf("%s is not registered", procedure)
		}
	}

	for procedure, spec := range specs {
		access, ok := auth.AccessOf(spec)
		if !ok {
			t.Errorf("%s has no access rule", procedure)
			continue
		}
		signedIn := access.GetTenantRole() != 0 || access.GetDeploymentAdmin()
		if access.GetPublic() == signedIn {
			t.Errorf("%s: a method is public, or it names who can call it: %v", procedure, access)
		}
	}

	if _, ok := auth.AccessOf(connect.Spec{Procedure: "/cmsy.v1.New/Method"}); ok {
		t.Error("a method without a declaration has an access rule")
	}
}

// A GET request has the message in the URL, and it can cross sites. So only
// methods that change nothing and take no secret allow it.
func TestMethodsWithoutSideEffects(t *testing.T) {
	want := []string{
		"/cmsy.v1.ApiTokenService/ListApiTokens",
		"/cmsy.v1.AssetService/GetAsset",
		"/cmsy.v1.AssetService/ListAssetUses",
		"/cmsy.v1.AssetService/ListAssets",
		"/cmsy.v1.AuditService/ListAuditEvents",
		"/cmsy.v1.AuthService/GetLoginPage",
		"/cmsy.v1.EntryService/CheckEntry",
		"/cmsy.v1.EntryService/GetEntry",
		"/cmsy.v1.EntryService/GetReviewCounts",
		"/cmsy.v1.EntryService/ListEntries",
		"/cmsy.v1.EntryService/ListEntryUses",
		"/cmsy.v1.EntryService/ListReady",
		"/cmsy.v1.EntryService/ListSentBack",
		"/cmsy.v1.LocaleService/ListLocales",
		"/cmsy.v1.LocaleService/PlanLocaleDeletion",
		"/cmsy.v1.ProfileService/GetMe",
		"/cmsy.v1.ProfileService/ListMySessions",
		"/cmsy.v1.ProviderService/GetProvider",
		"/cmsy.v1.ProviderService/GetProviderTest",
		"/cmsy.v1.SchemaService/ListContentTypes",
		"/cmsy.v1.SchemaService/PlanTypeDeletion",
		"/cmsy.v1.SetupService/GetSetupState",
		"/cmsy.v1.SystemService/GetInfo",
		"/cmsy.v1.TenantService/ListTenants",
		"/cmsy.v1.TenantService/ListWaitingUsers",
		"/cmsy.v1.UserService/ListInvites",
		"/cmsy.v1.UserService/ListUserSessions",
		"/cmsy.v1.UserService/ListUsers",
		"/cmsy.v1.WebhookService/ListDeliveries",
		"/cmsy.v1.WebhookService/ListWebhooks",
	}
	var got []string
	for _, procedure := range slices.Sorted(maps.Keys(registered(t))) {
		spec := registered(t)[procedure]
		if spec.IdempotencyLevel != connect.IdempotencyNoSideEffects {
			continue
		}
		got = append(got, procedure)
		method, ok := spec.Schema.(protoreflect.MethodDescriptor)
		if !ok {
			t.Fatalf("%s has no descriptor", procedure)
		}
		fields := method.Input().Fields()
		for i := range fields.Len() {
			name := string(fields.Get(i).Name())
			// page_token is a position in a list, not a secret.
			if name != "page_token" && (name == "token" || strings.Contains(name, "password") || strings.Contains(name, "secret")) {
				t.Errorf("%s takes %s in a URL", procedure, name)
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("methods = %v", got)
	}
}
