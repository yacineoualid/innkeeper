// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mariadb"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// MariaDB makes MariaDB databases and users (ADR-0023); *mariadb.Server
// is one.
type MariaDB interface {
	Installed() bool
	Ensure(ctx context.Context) error
	ApplyDatabase(ctx context.Context, name string) error
	DropDatabase(ctx context.Context, name string) error
	ApplyUser(ctx context.Context, u mariadb.User) error
	DropUser(ctx context.Context, name string) error
	Sizes(ctx context.Context, names []string) (map[string]uint64, error)
}

// databases reconciles databases and their users (ADR-0023). It installs
// MariaDB with a project's first MariaDB database; PostgreSQL comes in the
// next pull request, so its objects are reported degraded until then.
type databases struct {
	mariadb MariaDB
	objects func(kind string) []*agentv1.DesiredObject
}

// newDatabases returns the reconciler for a real server.
func newDatabases() *databases {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	return &databases{mariadb: mariadb.New(
		mariadb.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename},
		webstack.ExecRunner{},
	)}
}

func (d *databases) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	d.objects = objects
}

func (d *databases) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil {
		return failed("InvalidSpec", err.Error())
	}
	if engine == database.PostgreSQL {
		return degraded("EngineNotAvailable", "this version of the agent does not install PostgreSQL yet")
	}
	if err := d.mariadb.Ensure(ctx); err != nil {
		return failed("MariaDB", err.Error())
	}
	if spec := obj.GetDatabase(); spec != nil {
		err = d.mariadb.ApplyDatabase(ctx, spec.GetName())
	} else {
		err = d.mariadb.ApplyUser(ctx, mariadbUser(obj.GetDatabaseUser()))
	}
	if err != nil {
		return failed("MariaDB", err.Error())
	}
	return ready()
}

func mariadbUser(spec *agentv1.DatabaseUserSpec) mariadb.User {
	u := mariadb.User{
		Name: spec.GetName(), Verifier: spec.GetVerifier(), ConnectionLimit: spec.GetConnectionLimit(),
		Grants: make(map[string]string, len(spec.GetGrants())),
	}
	for _, g := range spec.GetGrants() {
		u.Grants[g.GetDatabase()] = g.GetPreset()
	}
	return u
}

// Delete drops a database with its data, or a user. A spec the agent never
// applied, or MariaDB that is not installed, leaves nothing to drop.
func (d *databases) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil || engine == database.PostgreSQL || !d.mariadb.Installed() {
		return deleted()
	}
	if err := d.mariadb.Ensure(ctx); err != nil {
		return failed("MariaDB", err.Error())
	}
	if spec := obj.GetDatabase(); spec != nil {
		err = d.mariadb.DropDatabase(ctx, spec.GetName())
	} else {
		err = d.mariadb.DropUser(ctx, obj.GetDatabaseUser().GetName())
	}
	if err != nil {
		return failed("MariaDB", err.Error())
	}
	return deleted()
}

// answer reads the sizes of an account's databases: only those in this
// node's desired state.
func (d *databases) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	rs := req.GetReadDatabaseSizes()
	if rs == nil {
		return nil, false
	}
	if err := account.CheckName(rs.GetAccount()); err != nil {
		return requestError(req, agentv1.AgentError_CODE_INVALID, err.Error()), true
	}
	var names []string
	if d.objects != nil {
		for _, o := range d.objects(database.Kind) {
			spec := o.GetDatabase()
			if o.GetDeleted() || spec.GetAccount() != rs.GetAccount() || spec.GetEngine() != database.MariaDB {
				continue
			}
			if database.CheckFullName(spec.GetAccount(), spec.GetName()) == nil {
				names = append(names, spec.GetName())
			}
		}
	}
	out := &agentv1.ReadDatabaseSizesResponse{}
	if len(names) > 0 && d.mariadb.Installed() {
		sizes, err := d.mariadb.Sizes(ctx, names)
		if err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error()), true
		}
		for _, n := range slices.Sorted(maps.Keys(sizes)) {
			out.Sizes = append(out.Sizes, &agentv1.DatabaseSize{Name: n, Engine: database.MariaDB, Bytes: sizes[n]})
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadDatabaseSizes{ReadDatabaseSizes: out}}, true
}

// checkDatabaseObject checks a database's or user's spec: its names belong
// to its account, its engine and presets are known, and its verifier has
// the engine's form. It returns the engine.
func checkDatabaseObject(obj *agentv1.DesiredObject) (string, error) {
	switch {
	case obj.GetDatabase() != nil:
		d := obj.GetDatabase()
		if err := database.CheckEngine(d.GetEngine()); err != nil {
			return "", err
		}
		return d.GetEngine(), database.CheckFullName(d.GetAccount(), d.GetName())
	case obj.GetDatabaseUser() != nil:
		u := obj.GetDatabaseUser()
		if err := database.CheckEngine(u.GetEngine()); err != nil {
			return "", err
		}
		if err := database.CheckFullName(u.GetAccount(), u.GetName()); err != nil {
			return "", err
		}
		if err := database.CheckVerifier(u.GetEngine(), u.GetVerifier()); err != nil {
			return "", err
		}
		if l := u.GetConnectionLimit(); l < 1 || l > 1000 {
			return "", fmt.Errorf("connection limit %d is not between 1 and 1000", l)
		}
		for _, g := range u.GetGrants() {
			if err := database.CheckFullName(u.GetAccount(), g.GetDatabase()); err != nil {
				return "", err
			}
			if err := database.CheckPreset(g.GetPreset()); err != nil {
				return "", err
			}
		}
		return u.GetEngine(), nil
	}
	return "", fmt.Errorf("the object of kind %s has no database spec", obj.GetKind())
}
