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
	// PermBackupsTake is looking into a project's backups and downloading what is in them.
	// Whoever changes a project has it, and keeps it while the project is suspended because
	// nobody paid, or because its product has ended (ADR-0050).
	PermBackupsTake = "backups.take"
	// PermProjectsRead and PermProjectsManage are about the projects
	// themselves, such as making and removing them, and are for staff.
	PermProjectsRead   = "projects.read"
	PermProjectsManage = "projects.manage"
	// PermProjectsMake is making and removing projects of a customer in the
	// places that it has (ADR-0035): its owners have it for their own.
	PermProjectsMake = "projects.make"
	// PermCustomersRead and PermCustomersManage are about the host's customers,
	// and are for staff.
	PermCustomersRead   = "customers.read"
	PermCustomersManage = "customers.manage"
	// PermBrandsManage is changing how the host looks to its customers (ADR-0067). Whoever sees
	// customers sees the brands.
	PermBrandsManage = "brands.manage"
	// PermPlansRead and PermPlansManage are about plans (ADR-0035), and are for
	// staff. Which project has which plan is about the project.
	PermPlansRead   = "plans.read"
	PermPlansManage = "plans.manage"
	// PermSalesRead and PermSalesManage are about what is sold, at which prices and by
	// whom (ADR-0045). They are for owners and those who do the billing: whoever runs
	// servers need not know what a customer pays.
	PermSalesRead   = "sales.read"
	PermSalesManage = "sales.manage"
	// PermBillingRead is about what a customer has to pay. Its owners have it for their
	// own; its other people see what there is, and no prices.
	PermBillingRead = "billing.read"
	// PermBillingManage is changing what a customer's bills will say, such as their address.
	PermBillingManage = "billing.manage"
	// PermTermsAgree is agreeing to the host's terms for a customer. Only its owners have
	// it: nobody on the staff can agree in their name.
	PermTermsAgree = "terms.agree"
	// PermPeopleRead and PermPeopleManage are about who is in a customer, and
	// who is a guest in one of its projects. A customer's owners have them for
	// their own; staff for all.
	PermPeopleRead     = "people.read"
	PermPeopleManage   = "people.manage"
	PermSettingsRead   = "settings.read"
	PermSettingsManage = "settings.manage"
	// PermRecoveryKit is an owner's: the kit opens all backups, wherever they
	// are, for as long as they are kept.
	PermRecoveryKit = "recovery.kit"
	// PermAiUse is asking a language model (ADR-0042), which costs money and sends
	// something out. What it gets to see is up to the other permissions of whoever asks.
	PermAiUse = "ai.use"
	// PermSupportRead is reading what customers have asked (ADR-0054), and PermSupportAnswer
	// answering them. Auditors have neither: people write there about themselves.
	PermSupportRead   = "support.read"
	PermSupportAnswer = "support.answer"
	// PermAnswersManage is writing what many read (ADR-0055), such as help pages.
	PermAnswersManage = "answers.manage"
	// PermProgramsManage is looking after programs of others and their keys (ADR-0057): a customer's
	// owners have it for their own, and staff for all customers. Those of the host are its owners'.
	PermProgramsManage = "programs.manage"
)

// permissions lists every known permission. A method that names another one
// is refused, and the control plane does not start.
var permissions = []string{
	PermStaffRead, PermStaffManage, PermAuditRead, PermJobsRead, PermJobsManage, PermNodesRead, PermNodesManage,
	PermHostingRead, PermHostingManage, PermBackupsTake, PermProjectsRead, PermProjectsManage, PermProjectsMake,
	PermCustomersRead, PermCustomersManage, PermBrandsManage, PermPlansRead, PermPlansManage, PermSalesRead, PermSalesManage, PermBillingRead, PermBillingManage, PermTermsAgree,
	PermPeopleRead, PermPeopleManage, PermSettingsRead, PermSettingsManage, PermRecoveryKit, PermAiUse, PermSupportRead, PermSupportAnswer, PermAnswersManage, PermProgramsManage,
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
			PermHostingRead, PermHostingManage, PermBackupsTake, PermProjectsRead, PermProjectsManage, PermProjectsMake,
			PermCustomersRead, PermCustomersManage, PermBrandsManage, PermPlansRead, PermPlansManage, PermSalesRead, PermSalesManage, PermBillingRead, PermBillingManage,
			PermPeopleRead, PermPeopleManage, PermSettingsRead, PermSettingsManage, PermRecoveryKit, PermAiUse, PermSupportRead, PermSupportAnswer, PermAnswersManage, PermProgramsManage,
		},
	},
	{
		ID:          RoleSysadmin,
		Name:        "System administrator",
		Description: "Runs servers, hosting and settings, and reads the audit log.",
		Permissions: []string{
			PermStaffRead, PermAuditRead, PermJobsRead, PermJobsManage, PermNodesRead, PermNodesManage,
			PermHostingRead, PermHostingManage, PermBackupsTake, PermProjectsRead, PermProjectsManage, PermProjectsMake,
			PermCustomersRead, PermCustomersManage, PermBrandsManage, PermPlansRead, PermPlansManage, PermPeopleRead, PermPeopleManage,
			PermSettingsRead, PermSettingsManage, PermAiUse, PermSupportRead, PermSupportAnswer, PermAnswersManage, PermProgramsManage,
		},
	},
	{
		ID:          RoleBilling,
		Name:        "Billing",
		Description: "Looks after products, prices, invoices and payments.",
		Permissions: []string{
			PermStaffRead, PermHostingRead, PermProjectsRead, PermCustomersRead, PermPlansRead, PermPeopleRead,
			PermSalesRead, PermSalesManage, PermBillingRead, PermBillingManage, PermSupportRead, PermSupportAnswer,
		},
	},
	{
		ID:          RoleSupport,
		Name:        "Support",
		Description: "Answers customers and looks after their services.",
		Permissions: []string{PermStaffRead, PermNodesRead, PermHostingRead, PermProjectsRead, PermCustomersRead, PermPlansRead, PermPeopleRead, PermSupportRead, PermSupportAnswer, PermAnswersManage},
	},
	{
		ID:          RoleAuditor,
		Name:        "Auditor",
		Description: "Reads the audit log, and changes nothing.",
		Permissions: []string{
			PermStaffRead, PermAuditRead, PermJobsRead, PermNodesRead, PermHostingRead, PermProjectsRead,
			PermCustomersRead, PermPlansRead, PermSalesRead, PermBillingRead, PermPeopleRead, PermSettingsRead,
		},
	},
}

// Roles returns the staff roles, from most to least powerful.
func Roles() []Role {
	return cloneRoles(roles)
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
	if roleID == RoleProgram {
		return slices.Contains(programPermissions, p)
	}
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
// least powerful. They hold in the customer and in its own projects.
var customerRoles = []Role{
	{
		ID: CustomerOwner, Name: "Owner",
		Description: "Sees and changes all of the customer's projects, makes new ones in its places, sees what it pays for, and says who else may.",
		Permissions: []string{PermHostingRead, PermHostingManage, PermBackupsTake, PermProjectsMake, PermPeopleRead, PermPeopleManage, PermBillingRead, PermBillingManage, PermTermsAgree, PermProgramsManage},
	},
	{
		ID: CustomerMember, Name: "Member",
		Description: "Sees and changes all of the customer's projects.",
		Permissions: []string{PermHostingRead, PermHostingManage, PermBackupsTake, PermPeopleRead},
	},
	{
		ID: CustomerReadOnly, Name: "Read-only",
		Description: "Sees all of the customer's projects, without files, secrets and terminals.",
		Permissions: []string{PermHostingRead},
	},
}

// guestRoles are those of people who are let into one project only.
var guestRoles = []Role{
	{
		ID: CustomerMember, Name: "Member",
		Description: "Sees and changes this project, and no other.",
		Permissions: []string{PermHostingRead, PermHostingManage, PermBackupsTake},
	},
	{
		ID: CustomerReadOnly, Name: "Read-only",
		Description: "Sees this project, without files, secrets and terminals.",
		Permissions: []string{PermHostingRead},
	},
}

// resellerPermissions are what a role in a reseller grants with the reseller's customers, and in
// their projects (ADR-0068). The roles are those of a customer, as a reseller is one: in the
// reseller's own projects they grant what they grant everywhere. What is about money counts only for a
// reseller who sells here, for their own firm (ADR-0069), and the settings are those of that firm.
var resellerPermissions = map[string][]string{
	CustomerOwner: {
		PermHostingRead, PermHostingManage, PermBackupsTake, PermProjectsRead, PermProjectsManage, PermProjectsMake,
		PermCustomersRead, PermCustomersManage, PermPeopleRead, PermPeopleManage, PermPlansRead, PermPlansManage,
		PermBrandsManage, PermSupportRead, PermSupportAnswer, PermProgramsManage,
		PermSalesRead, PermSalesManage, PermBillingRead, PermBillingManage, PermSettingsRead, PermSettingsManage,
	},
	CustomerMember: {
		PermHostingRead, PermHostingManage, PermBackupsTake, PermProjectsRead, PermProjectsManage, PermProjectsMake,
		PermCustomersRead, PermCustomersManage, PermPeopleRead, PermPlansRead, PermSupportRead, PermSupportAnswer,
	},
	CustomerReadOnly: {PermHostingRead, PermProjectsRead, PermCustomersRead, PermPeopleRead, PermPlansRead, PermSupportRead},
}

// ResellerPermissions returns what a role in a reseller grants with its customers, also while the host
// has stopped the reseller.
func ResellerPermissions(role string, stopped bool) []string {
	return slices.DeleteFunc(slices.Clone(resellerPermissions[role]), func(p string) bool { return stopped && !ResellerWhileStopped(p) })
}

// ResellerGrants returns what a role in a customer grants with the customers of that one: as a reseller,
// also while the host has stopped them, and for the books of whoever was one and sold here. What is about
// money is so only for one who sells here, or did: the books outlive the reseller.
func ResellerGrants(role string, reseller, stopped, sells bool) []string {
	switch {
	case reseller && sells:
		return ResellerPermissions(role, stopped)
	case reseller:
		return slices.DeleteFunc(ResellerPermissions(role, stopped), AboutMoney)
	case sells:
		return slices.DeleteFunc(ResellerPermissions(role, false), func(p string) bool { return !AboutMoney(p) })
	}
	return nil
}

// ResellerWhileStopped reports whether a reseller's people keep permission p while the host has stopped
// them, such as for a bill (ADR-0068, decision 14): they see all, and nobody who asks for help is left
// alone, but nothing changes. If they sell here, their customers have contracts and bills that go on
// (ADR-0069, decision 18): so they still look after these, and sell nothing new, which sellers.New sees to.
// Keys can be ended at any time, and one that is made meanwhile does no more than they can.
func ResellerWhileStopped(p string) bool {
	if AboutMoney(p) {
		return true
	}
	switch p {
	case PermSettingsRead, PermHostingRead, PermProjectsRead, PermCustomersRead, PermPeopleRead, PermPlansRead, PermSupportRead, PermSupportAnswer, PermProgramsManage:
		return true
	}
	return false
}

// ResellerCan reports whether a role in a reseller grants permission p with the reseller's customers,
// and in their projects. Unknown roles grant nothing.
func ResellerCan(role, p string) bool { return slices.Contains(resellerPermissions[role], p) }

// CustomerRoles returns the roles that people can have in a customer, from
// most to least powerful.
func CustomerRoles() []Role { return cloneRoles(customerRoles) }

// GuestRoles returns the roles that people can have in one project only.
func GuestRoles() []Role { return cloneRoles(guestRoles) }

func cloneRoles(in []Role) []Role {
	out := make([]Role, len(in))
	for i, r := range in {
		r.Permissions = slices.Clone(r.Permissions)
		out[i] = r
	}
	return out
}

// CustomerCan reports whether a role in a customer grants permission p there
// and in its projects. Unknown roles grant nothing.
func CustomerCan(role, p string) bool { return has(customerRoles, role, p) }

// ForBuyers reports whether permission p is about what the host sells to a customer. Whoever has never
// bought from it, and is looked after by a reseller, does not get it from any role (ADR-0068).
func ForBuyers(p string) bool {
	return p == PermBillingRead || p == PermBillingManage || p == PermTermsAgree
}

// AboutMoney reports whether permission p is about what is sold here, or bought.
func AboutMoney(p string) bool { return p == PermSalesRead || p == PermSalesManage || ForBuyers(p) }

// GuestCan reports whether a role in one project grants permission p there.
func GuestCan(role, p string) bool { return has(guestRoles, role, p) }

// WhileSuspended reports whether a customer's people keep permission p in a
// project that is suspended (ADR-0044): they see it, and change nothing. Unless
// the staff did it, who may have to look at what is in it first, people can take
// their data along.
func WhileSuspended(p string, byStaff bool) bool {
	return p == PermHostingRead || p == PermPeopleRead || p == PermBackupsTake && !byStaff
}

// ResellerWhileSuspended is WhileSuspended for the people of the reseller who looks after the project's
// customer, if somebody else than they suspended it. They work in it no more than the customer does,
// and look after it as before: they see who has it, say which program sells it, and can suspend it for reasons of
// their own.
func ResellerWhileSuspended(p string, byStaff bool) bool {
	return WhileSuspended(p, byStaff) || !forCustomers(p) || p == PermProgramsManage
}

func has(roles []Role, id, p string) bool {
	return slices.ContainsFunc(roles, func(r Role) bool { return r.ID == id && slices.Contains(r.Permissions, p) })
}

// forCustomers reports whether some customer's role grants permission p, so
// that people who are not on the staff can call a method that needs it.
func forCustomers(p string) bool {
	return slices.ContainsFunc(customerRoles, func(r Role) bool { return slices.Contains(r.Permissions, p) })
}

// forResellers reports whether some role in a reseller grants permission p with its customers.
func forResellers(p string) bool {
	for _, of := range resellerPermissions {
		if slices.Contains(of, p) {
			return true
		}
	}
	return false
}
