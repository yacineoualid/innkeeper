// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// RoleProgram is what a program of the host's is on the staff (ADR-0057). Nobody can be given it.
const RoleProgram = "program"

// programPermissions are those that some method needs which programs may call. What a program may do
// with them is up to what is ticked for it. A method that needs another one is no method for
// programs: the control plane does not start then.
var programPermissions = []string{
	PermCustomersRead, PermCustomersManage, PermProjectsRead, PermProjectsManage, PermProjectsMake, PermPlansRead,
	PermHostingRead, PermHostingManage, PermBillingRead, PermBillingManage, PermSalesRead, PermSalesManage,
	PermSupportRead, PermSupportAnswer, PermNodesRead, PermNodesManage,
}

// customersPrograms are those that a program of a customer's can have there.
var customersPrograms = []string{PermHostingRead, PermHostingManage, PermProjectsMake, PermBillingRead}

// Level is how much a program may do in an area.
type Level int

// The levels: each has what the one before has.
const (
	See Level = iota + 1
	Change
	All
)

// Program is what is ticked for a program, and where.
type Program struct {
	// Key is the ID of the key that it came with.
	Key uuid.UUID
	// Customer is whose it is; uuid.Nil for the host's. Project is the only one that it is for;
	// uuid.Nil for all.
	Customer, Project uuid.UUID
	// Reseller is whose it is if it is for what a reseller looks after here (ADR-0069). It does there what
	// their owners can, as far as it is ticked. Firm is the one as which they sell, if they do.
	Reseller, Firm uuid.UUID
	// May is how much it may do, by area.
	May map[string]Level
	// From are the networks from which its keys work; none for all.
	From []netip.Prefix
}

// OfHost reports whether it is one of the host's that is for all of it.
func (p *Program) OfHost() bool {
	return p.Customer == uuid.Nil && p.Project == uuid.Nil && p.Reseller == uuid.Nil
}

// Place is where somebody sees and does things who does not do so by a role of their own: whoever
// looks at a customer's panel, and a program of a customer's, or for one project. With a project, it
// is only that one, as long as it is the customer's; uuid.Nil is the host. The program of a reseller has the role
// of their owners.
func (p *Principal) Place() (customer, project uuid.UUID, ok bool) {
	switch {
	case p.Look != nil:
		return p.Look.Customer, p.Look.Project, true
	case p.Program != nil && !p.Program.OfHost() && p.Program.Reseller == uuid.Nil:
		return p.Program.Customer, p.Program.Project, true
	}
	return uuid.Nil, uuid.Nil, false
}

// CanThere reports whether they have a permission in their Place.
func (p *Principal) CanThere(permission string) bool {
	return p.Look != nil && p.Look.Can(permission) || p.Program != nil && slices.Contains(customersPrograms, permission)
}

// ErrBadKey is what an Authenticator returns for a key that is not good. The call is refused then,
// also where nobody has to be signed in.
var ErrBadKey = errors.New("no such key")

var (
	errBadKey     = connect.NewError(connect.CodeUnauthenticated, "this key is not good: it has ended, its program was stopped, or it was not copied in full")
	errFromThere  = connect.NewError(connect.CodePermissionDenied, "this key does not work from your address")
	errHostsOnly  = connect.NewError(connect.CodePermissionDenied, "only programs of the host can call this")
	errOneProject = connect.NewError(connect.CodePermissionDenied, "this program is for one project, and this is about more than that")
	errNoPrograms = connect.NewError(connect.CodePermissionDenied, "programs cannot call this")
)

// badKey refuses a call with a key that is not good. Whoever tries many has to wait.
func (c Checks) badKey(ctx context.Context, procedure string) error {
	c.Log.InfoContext(ctx, "a call with a key that is not good", "procedure", procedure, "peer", PeerAddr(ctx))
	if c.Public != nil {
		if ok, wait := c.Public.Allow(PeerAddr(ctx)); !ok {
			return RateLimitError(ctx, wait)
		}
	}
	return errBadKey
}

// program refuses a program's call of a method that programs may not call, or not this one.
func (c Checks) program(ctx context.Context, procedure string, r Rule, md protoreflect.MethodDescriptor, p *Principal) error {
	if c.Programs != nil {
		if ok, wait := c.Programs.AllowPerson(p.UserID); !ok {
			c.Log.WarnContext(ctx, "a program calls too often", "procedure", procedure, "program", p.UserID)
			return tooMany(ctx, wait, "too many requests; wait a moment and try again")
		}
	}
	if from := p.Program.From; len(from) > 0 && !slices.ContainsFunc(from, func(n netip.Prefix) bool { return n.Contains(PeerAddr(ctx)) }) {
		c.Log.WarnContext(ctx, "a key from an address where it does not work", "program", p.UserID, "peer", PeerAddr(ctx))
		return errFromThere
	}
	how := ProgramOf(md)
	if how == nil {
		return errNoPrograms
	}
	switch where := p.Program.Where(); {
	case where == ForHost || r.isFor(where, md):
	case where == ForProject && r.isFor(ForCustomer, md):
		return errOneProject
	default:
		return errHostsOnly
	}
	if need := r.level(md); p.Program.May[how.GetArea()] < need {
		area, _ := areaByID(how.GetArea())
		return connect.NewError(connect.CodePermissionDenied, fmt.Sprintf("this program may not do that: it needs %q for %s", need, area.Name))
	}
	return nil
}

var levelNames = map[Level]string{See: "see", Change: "see and change", All: "all"}

func (l Level) String() string { return levelNames[l] }

// Needs says what has to be ticked for a program that calls a method, and for which programs it is besides those
// of the host.
func Needs(md protoreflect.MethodDescriptor) (a Area, l Level, also []Where) {
	r := RuleOf(md)
	a, _ = areaByID(ProgramOf(md).GetArea())
	for _, w := range []Where{ForReseller, ForCustomer, ForProject} {
		if r.isFor(w, md) {
			also = append(also, w)
		}
	}
	return a, r.level(md), also
}

// level is how much a program has to be allowed to for a method.
func (r Rule) level(md protoreflect.MethodDescriptor) Level {
	switch {
	case r.StepUp:
		return All
	case changesNothing(md) || strings.HasSuffix(r.Permission, ".read"):
		return See
	}
	return Change
}

// Area is a part of the interface for programs.
type Area struct {
	ID, Name string
	// About is what belongs to it, and All what the level All has that Change has not.
	About, All string
	// Most is the highest level that there is, in the place that ProgramAreas was asked about.
	Most Level
}

// areas are all of them, in the order in which people read them.
var areas = []Area{
	{ID: "customers", Name: "Customers", About: "Your customers and their names", All: "add and remove customers"},
	{ID: "projects", Name: "Projects", About: "Projects, their limits and what they use, and places for more", All: "remove and suspend projects"},
	{ID: "sites", Name: "Sites", About: "Sites with their domains, rules, logs, page cache and WordPress, and the app catalogue"},
	{ID: "dns", Name: "DNS", About: "Domains whose DNS is here, and their records", All: "remove a domain's DNS"},
	{ID: "mail", Name: "Email", About: "Mailboxes and addresses, and what became of messages. Never what is in them", All: "remove mailboxes, and a domain's mail"},
	{ID: "apps", Name: "Apps", About: "Apps, workers, jobs and container apps, with their environment and logs"},
	{ID: "databases", Name: "Databases", About: "Databases and their users. A new password is shown once", All: "remove databases"},
	{ID: "backups", Name: "Backups", About: "When backups were made, and making one now. Never what is in them"},
	{ID: "products", Name: "Products and orders", About: "What is sold, who has what, vouchers, and orders"},
	{ID: "bills", Name: "Bills and payments", About: "Bills, payments, and to whom they are"},
	{ID: "domains", Name: "Sold domains", About: "Domains that customers have through you, and what they cost"},
	{ID: "tickets", Name: "Tickets", About: "What customers asked, and the answers. Never what they sent as a secret"},
	{ID: "alerts", Name: "Alerts and advice", About: "What is wrong now, and what is not as it should be"},
	{ID: "servers", Name: "Servers", About: "How the servers are, mail that waits, and who is kept out"},
	{ID: "elsewhere", Name: "Sold in another program", About: "For a program such as WHMCS: makes, suspends and changes what is sold there. It reaches only that, and what you give to it", All: "end what is sold there"},
	{ID: "letting_in", Name: "Letting customers in", About: "Opens the panel here as a customer, without a passkey, with all that they see there. Only for customers who have nothing here but what is sold there"},
	{ID: "events", Name: "What happened", About: "That something happened, such as a new customer or a payment: with IDs, and nothing of people"},
}

func areaByID(id string) (Area, bool) {
	i := slices.IndexFunc(areas, func(a Area) bool { return a.ID == id })
	if i < 0 {
		return Area{}, false
	}
	return areas[i], true
}

// Where says for what a program is.
type Where int

// A program is for all that the host has, for what a customer has, for a single project of either, or for what a
// reseller looks after.
const (
	ForHost Where = iota
	ForCustomer
	ForProject
	ForReseller
)

// Where says for what the program is.
func (p *Program) Where() Where {
	if p.Reseller != uuid.Nil {
		return ForReseller
	}
	return WhereOf(p.Customer != uuid.Nil, p.Project != uuid.Nil)
}

// WhereOf says for what a program is that is a customer's, or for one project.
func WhereOf(customers, project bool) Where {
	switch {
	case project:
		return ForProject
	case customers:
		return ForCustomer
	}
	return ForHost
}

// inProjects are the kinds of things that are in a project.
var inProjects = []optionsv1.Names{
	optionsv1.Names_NAMES_PROJECT, optionsv1.Names_NAMES_SITE, optionsv1.Names_NAMES_PROCESS, optionsv1.Names_NAMES_CONTAINER_APP,
	optionsv1.Names_NAMES_DATABASE, optionsv1.Names_NAMES_DATABASE_USER, optionsv1.Names_NAMES_BACKUP,
	optionsv1.Names_NAMES_ZONE, optionsv1.Names_NAMES_MAIL_DOMAIN, optionsv1.Names_NAMES_MAILBOX,
}

// isFor reports whether a method is one for a program there: whoever has one project only has nothing
// of what is the customer's as a whole, such as its bills.
func (r Rule) isFor(w Where, md protoreflect.MethodDescriptor) bool {
	if ProgramOf(md) == nil {
		return false
	}
	if w == ForHost {
		return true
	}
	if w == ForReseller {
		// What their people can call: about their customers, and about what is their own as a reseller.
		return r.forOthers() && forResellers(r.Permission)
	}
	if !slices.Contains(customersPrograms, r.Permission) {
		return false
	}
	if w == ForCustomer || r.Own {
		return true
	}
	for i := range md.Input().Fields().Len() {
		if slices.Contains(inProjects, namesOf(md.Input().Fields().Get(i))) {
			return true
		}
	}
	return false
}

// ProgramAreas returns the areas that a program can have there, with what there is in them.
func ProgramAreas(w Where) []Area {
	most := map[string]Level{}
	eachMethod(protoregistry.GlobalFiles, func(md protoreflect.MethodDescriptor) {
		r := RuleOf(md)
		if !r.isFor(w, md) {
			return
		}
		area := ProgramOf(md).GetArea()
		most[area] = max(most[area], r.level(md))
	})
	var out []Area
	for _, a := range areas {
		if a.Most = most[a.ID]; a.Most == 0 {
			continue
		}
		if a.Most < All {
			a.All = ""
		}
		out = append(out, a)
	}
	return out
}

// eachMethod calls f with every method of Innkeeper's.
func eachMethod(files *protoregistry.Files, f func(protoreflect.MethodDescriptor)) {
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if strings.HasPrefix(string(fd.Package()), "innkeeper.") {
			for i := range fd.Services().Len() {
				methods := fd.Services().Get(i).Methods()
				for j := range methods.Len() {
					f(methods.Get(j))
				}
			}
		}
		return true
	})
}

// checkProgram reports why programs cannot call a method of which the contract says that they may,
// or nil.
func (r Rule) checkProgram(md protoreflect.MethodDescriptor) error {
	how := ProgramOf(md)
	if how == nil {
		return nil
	}
	verb, path := PathOf(how)
	_, known := areaByID(how.GetArea())
	switch {
	case !known:
		return fmt.Errorf("there is no area %q for programs", how.GetArea())
	case !strings.HasPrefix(path, "/"):
		return errors.New("programs have no path to it")
	case r.Access != optionsv1.Access_ACCESS_UNSPECIFIED || !slices.Contains(programPermissions, r.Permission):
		return errors.New("a method for programs needs a permission, and one that programs can have")
	case md.IsStreamingClient() || md.IsStreamingServer():
		return errors.New("programs cannot call a method that streams")
	case (verb == "GET") != (r.level(md) == See):
		return fmt.Errorf("%s does not fit how much it changes", verb)
	}
	return nil
}

// ProgramOf returns how programs call a method, or nil if they may not.
func ProgramOf(md protoreflect.MethodDescriptor) *optionsv1.Program {
	if md == nil {
		return nil
	}
	opts, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok || opts == nil || !proto.HasExtension(opts, optionsv1.E_Program) {
		return nil
	}
	p, _ := proto.GetExtension(opts, optionsv1.E_Program).(*optionsv1.Program)
	return p
}

// PathOf returns the verb and the path of a method for programs.
func PathOf(p *optionsv1.Program) (verb, path string) {
	switch v := p.GetPath().(type) {
	case *optionsv1.Program_Get:
		return "GET", v.Get
	case *optionsv1.Program_Post:
		return "POST", v.Post
	case *optionsv1.Program_Put:
		return "PUT", v.Put
	case *optionsv1.Program_Patch:
		return "PATCH", v.Patch
	case *optionsv1.Program_Delete:
		return "DELETE", v.Delete
	}
	return "", ""
}
