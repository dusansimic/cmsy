package auth

import (
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// The roles and the statuses of users in the database.
const (
	RoleWriter          = "writer"
	RoleEditor          = "editor"
	RoleAdmin           = "admin"
	RoleDeploymentAdmin = "deployment_admin"

	StatusPending  = "pending"
	StatusActive   = "active"
	StatusDisabled = "disabled"
	StatusRejected = "rejected"
)

var roles = map[string]cmsyv1.Role{
	RoleWriter:          cmsyv1.Role_ROLE_WRITER,
	RoleEditor:          cmsyv1.Role_ROLE_EDITOR,
	RoleAdmin:           cmsyv1.Role_ROLE_ADMIN,
	RoleDeploymentAdmin: cmsyv1.Role_ROLE_DEPLOYMENT_ADMIN,
}

var statuses = map[string]cmsyv1.UserStatus{
	StatusPending:  cmsyv1.UserStatus_USER_STATUS_PENDING,
	StatusActive:   cmsyv1.UserStatus_USER_STATUS_ACTIVE,
	StatusDisabled: cmsyv1.UserStatus_USER_STATUS_DISABLED,
	StatusRejected: cmsyv1.UserStatus_USER_STATUS_REJECTED,
}

// RoleOf changes a role of the database into a role of the API.
func RoleOf(role string) cmsyv1.Role { return roles[role] }

// StatusOf changes a status of the database into a status of the API.
func StatusOf(status string) cmsyv1.UserStatus { return statuses[status] }

// RoleName is the role in the database. It is empty for an unknown role.
func RoleName(role cmsyv1.Role) string {
	for name, r := range roles {
		if r == role {
			return name
		}
	}
	return ""
}

// StatusName is the status in the database. It is empty for an unknown status.
func StatusName(status cmsyv1.UserStatus) string {
	for name, s := range statuses {
		if s == status {
			return name
		}
	}
	return ""
}

// tenantRoleAllows tells if a tenant user with the role has the rights of the
// lowest role. Admin has all rights of editor, and editor all of writer. The
// deployment admin is not a tenant role.
func tenantRoleAllows(role, lowest cmsyv1.Role) bool {
	return lowest != cmsyv1.Role_ROLE_UNSPECIFIED && role >= lowest && role <= cmsyv1.Role_ROLE_ADMIN
}
