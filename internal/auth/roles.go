// SPDX-License-Identifier: AGPL-3.0-only

package auth

import "slices"

// Permissions that API methods can require with the
// (innkeeper.options.v1.permission) option (ADR-0010).
const (
	PermStaffRead   = "staff.read"
	PermStaffManage = "staff.manage"
	PermAuditRead   = "audit.read"
	PermJobsRead    = "jobs.read"
	PermJobsManage  = "jobs.manage"
	PermNodesRead   = "nodes.read"
	PermNodesManage = "nodes.manage"
	// PermHostingRead and PermHostingManage are about what is in a project.
	// Customers have them in their own projects (ADR-0034); staff in all.
	PermHostingRead   = "hosting.read"
	PermHostingManage = "hosting.manage"
	// PermProjectsRead and PermProjectsManage are about the projects
	// themselves, such as making and removing them, and are for staff.
	PermProjectsRead   = "projects.read"
	PermProjectsManage = "projects.manage"
	PermSettingsRead   = "settings.read"
	PermSettingsManage = "settings.manage"
	// PermRecoveryKit is an owner's: the kit opens all backups, wherever they
	// are, for as long as they are kept.
	PermRecoveryKit = "recovery.kit"
)

// permissions lists every known permission. A method that names another one
// is refused, and the control plane does not start.
var permissions = []string{
	PermStaffRead, PermStaffManage, PermAuditRead, PermJobsRead, PermJobsManage, PermNodesRead, PermNodesManage,
	PermHostingRead, PermHostingManage, PermProjectsRead, PermProjectsManage,
	PermSettingsRead, PermSettingsManage, PermRecoveryKit,
}

// KnownPermission reports whether p is a permission the control plane knows.
func KnownPermission(p string) bool { return slices.Contains(permissions, p) }

// Role IDs of the host organisation's staff.
const (
	RoleOwner    = "owner"
	RoleSysadmin = "sysadmin"
	RoleBilling  = "billing"
	RoleSupport  = "support"
	RoleAuditor  = "auditor"
)

// Role is a named set of permissions.
type Role struct {
	ID          string
	Name        string
	Description string
	Permissions []string
}

// roles are the built-in staff roles, from most to least powerful.
var roles = []Role{
	{
		ID:          RoleOwner,
		Name:        "Owner",
		Description: "Full control of the installation, including staff and roles.",
		Permissions: []string{
			PermStaffRead, PermStaffManage, PermAuditRead, PermJobsRead, PermJobsManage, PermNodesRead, PermNodesManage,
			PermHostingRead, PermHostingManage, PermProjectsRead, PermProjectsManage,
			PermSettingsRead, PermSettingsManage, PermRecoveryKit,
		},
	},
	{
		ID:          RoleSysadmin,
		Name:        "System administrator",
		Description: "Runs servers, hosting and settings, and reads the audit log.",
		Permissions: []string{
			PermStaffRead, PermAuditRead, PermJobsRead, PermJobsManage, PermNodesRead, PermNodesManage,
			PermHostingRead, PermHostingManage, PermProjectsRead, PermProjectsManage,
			PermSettingsRead, PermSettingsManage,
		},
	},
	{
		ID:          RoleBilling,
		Name:        "Billing",
		Description: "Handles customers, invoices and payments.",
		Permissions: []string{PermStaffRead, PermHostingRead, PermProjectsRead},
	},
	{
		ID:          RoleSupport,
		Name:        "Support",
		Description: "Answers customers and looks after their services.",
		Permissions: []string{PermStaffRead, PermNodesRead, PermHostingRead, PermProjectsRead},
	},
	{
		ID:          RoleAuditor,
		Name:        "Auditor",
		Description: "Reads the audit log, and changes nothing.",
		Permissions: []string{
			PermStaffRead, PermAuditRead, PermJobsRead, PermNodesRead, PermHostingRead, PermProjectsRead, PermSettingsRead,
		},
	},
}

// Roles returns the staff roles, from most to least powerful.
func Roles() []Role {
	out := make([]Role, len(roles))
	for i, r := range roles {
		r.Permissions = slices.Clone(r.Permissions)
		out[i] = r
	}
	return out
}

// RoleByID returns the role with the given ID.
func RoleByID(id string) (Role, bool) {
	for _, r := range roles {
		if r.ID == id {
			r.Permissions = slices.Clone(r.Permissions)
			return r, true
		}
	}
	return Role{}, false
}

// grants reports whether the role with the given ID grants permission p.
// Unknown roles, including the empty one, grant nothing.
func grants(roleID, p string) bool {
	r, ok := RoleByID(roleID)
	return ok && slices.Contains(r.Permissions, p)
}

// Roles of people in a customer, or in one project (ADR-0034). The ID of the
// first is that of the staff's owner too: what a role grants depends on where
// somebody has it.
const (
	CustomerOwner    = "owner"
	CustomerMember   = "member"
	CustomerReadOnly = "read_only"
)

// customerRoles are the built-in roles of a customer's people, from most to
// least powerful. They hold in the customer's own projects.
var customerRoles = []Role{
	{
		ID: CustomerOwner, Name: "Owner",
		Description: "Sees and changes all of the customer's projects, and says who may.",
		Permissions: []string{PermHostingRead, PermHostingManage},
	},
	{
		ID: CustomerMember, Name: "Member",
		Description: "Sees and changes all of the customer's projects.",
		Permissions: []string{PermHostingRead, PermHostingManage},
	},
	{
		ID: CustomerReadOnly, Name: "Read-only",
		Description: "Sees the customer's projects, without files, secrets and terminals.",
		Permissions: []string{PermHostingRead},
	},
}

// customerGrants reports whether a role in a customer, or in one project,
// grants permission p. Unknown roles grant nothing.
func customerGrants(roleID, p string) bool {
	return slices.ContainsFunc(customerRoles, func(r Role) bool { return r.ID == roleID && slices.Contains(r.Permissions, p) })
}

// forCustomers reports whether some customer's role grants permission p, so
// that people who are not on the staff can call a method that needs it.
func forCustomers(p string) bool {
	return slices.ContainsFunc(customerRoles, func(r Role) bool { return slices.Contains(r.Permissions, p) })
}
