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
	"github.com/yacineoualid/innkeeper/internal/agent/postgres"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Engine makes one engine's databases and users (ADR-0023);
// *mariadb.Server and *postgres.Server are engines.
type Engine interface {
	Installed() bool
	Ensure(ctx context.Context) error
	ApplyDatabase(ctx context.Context, name string) error
	DropDatabase(ctx context.Context, name string) error
	ApplyUser(ctx context.Context, u database.User) error
	DropUser(ctx context.Context, name string) error
	Sizes(ctx context.Context, names []string) (map[string]uint64, error)
}

// databases reconciles databases and their users (ADR-0023). It installs
// an engine with a project's first database of it.
type databases struct {
	engines map[string]Engine
	objects func(kind string) []*agentv1.DesiredObject
}

// newDatabases returns the reconciler for a real server.
func newDatabases() *databases {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	return &databases{engines: map[string]Engine{
		database.MariaDB: mariadb.New(
			mariadb.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename},
			webstack.ExecRunner{}),
		database.PostgreSQL: postgres.New(
			postgres.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename},
			webstack.ExecRunner{}),
	}}
}

func (d *databases) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	d.objects = objects
}

// engineName is an engine's name in reasons and messages.
func engineName(engine string) string {
	if engine == database.PostgreSQL {
		return "PostgreSQL"
	}
	return "MariaDB"
}

func (d *databases) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil {
		return failed("InvalidSpec", err.Error())
	}
	e := d.engines[engine]
	if e == nil {
		return degraded("EngineNotAvailable", "this agent does not run "+engineName(engine))
	}
	if err := e.Ensure(ctx); err != nil {
		return failed(engineName(engine), err.Error())
	}
	if spec := obj.GetDatabase(); spec != nil {
		err = e.ApplyDatabase(ctx, spec.GetName())
	} else {
		err = e.ApplyUser(ctx, userOf(obj.GetDatabaseUser()))
	}
	if err != nil {
		return failed(engineName(engine), err.Error())
	}
	return ready()
}

func userOf(spec *agentv1.DatabaseUserSpec) database.User {
	u := database.User{
		Name: spec.GetName(), Verifier: spec.GetVerifier(), ConnectionLimit: spec.GetConnectionLimit(),
		Grants: make(map[string]string, len(spec.GetGrants())),
	}
	for _, g := range spec.GetGrants() {
		u.Grants[g.GetDatabase()] = g.GetPreset()
	}
	return u
}

// Delete drops a database with its data, or a user. A spec the agent never
// applied, or an engine that is not installed, leaves nothing to drop.
func (d *databases) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil {
		return deleted()
	}
	e := d.engines[engine]
	if e == nil || !e.Installed() {
		return deleted()
	}
	if err := e.Ensure(ctx); err != nil {
		return failed(engineName(engine), err.Error())
	}
	if spec := obj.GetDatabase(); spec != nil {
		err = e.DropDatabase(ctx, spec.GetName())
	} else {
		err = e.DropUser(ctx, obj.GetDatabaseUser().GetName())
	}
	if err != nil {
		return failed(engineName(engine), err.Error())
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
	byEngine := map[string][]string{}
	if d.objects != nil {
		for _, o := range d.objects(database.Kind) {
			spec := o.GetDatabase()
			if o.GetDeleted() || spec.GetAccount() != rs.GetAccount() {
				continue
			}
			if database.CheckFullName(spec.GetAccount(), spec.GetName()) == nil {
				byEngine[spec.GetEngine()] = append(byEngine[spec.GetEngine()], spec.GetName())
			}
		}
	}
	out := &agentv1.ReadDatabaseSizesResponse{}
	for _, engine := range slices.Sorted(maps.Keys(byEngine)) {
		e := d.engines[engine]
		if e == nil || !e.Installed() {
			continue
		}
		sizes, err := e.Sizes(ctx, byEngine[engine])
		if err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, engineName(engine)+": "+err.Error()), true
		}
		for _, n := range slices.Sorted(maps.Keys(sizes)) {
			out.Sizes = append(out.Sizes, &agentv1.DatabaseSize{Name: n, Engine: engine, Bytes: sizes[n]})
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
