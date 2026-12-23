package auth

import (
	"testing"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

func TestRoleRights(t *testing.T) {
	const (
		none       = cmsyv1.Role_ROLE_UNSPECIFIED
		writer     = cmsyv1.Role_ROLE_WRITER
		editor     = cmsyv1.Role_ROLE_EDITOR
		admin      = cmsyv1.Role_ROLE_ADMIN
		deployment = cmsyv1.Role_ROLE_DEPLOYMENT_ADMIN
	)
	// The lowest roles that each role has the rights of.
	for role, allowed := range map[cmsyv1.Role][]cmsyv1.Role{
		writer:     {writer},
		editor:     {writer, editor},
		admin:      {writer, editor, admin},
		deployment: nil,
		none:       nil,
	} {
		for _, lowest := range []cmsyv1.Role{none, writer, editor, admin, deployment} {
			want := false
			for _, a := range allowed {
				want = want || a == lowest
			}
			if got := tenantRoleAllows(role, lowest); got != want {
				t.Errorf("%v for %v: %v", role, lowest, got)
			}
		}
	}
}

func TestRoleNames(t *testing.T) {
	for _, name := range []string{RoleWriter, RoleEditor, RoleAdmin, RoleDeploymentAdmin} {
		if got := RoleName(RoleOf(name)); got != name {
			t.Errorf("%s: %q", name, got)
		}
	}
	for _, name := range []string{StatusPending, StatusActive, StatusDisabled, StatusRejected} {
		if got := StatusName(StatusOf(name)); got != name {
			t.Errorf("%s: %q", name, got)
		}
	}
	if RoleName(cmsyv1.Role_ROLE_UNSPECIFIED) != "" || StatusName(cmsyv1.UserStatus_USER_STATUS_UNSPECIFIED) != "" {
		t.Error("an unspecified value has a name")
	}
}
