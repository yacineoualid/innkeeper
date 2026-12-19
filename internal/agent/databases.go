// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// databases reconciles databases and their users (ADR-0023). This version
// of the agent checks their specs but installs no engine yet, so it reports
// them degraded; MariaDB and PostgreSQL come in the next pull requests.
type databases struct{}

func newDatabases() databases { return databases{} }

func (databases) Apply(_ context.Context, obj *agentv1.DesiredObject) Result {
	engine, err := checkDatabaseObject(obj)
	if err != nil {
		return failed("InvalidSpec", err.Error())
	}
	name := "MariaDB"
	if engine == database.PostgreSQL {
		name = "PostgreSQL"
	}
	return degraded("EngineNotAvailable", "this version of the agent does not install "+name+" yet")
}

// Delete has nothing to drop: Apply made nothing.
func (databases) Delete(context.Context, *agentv1.DesiredObject) Result { return deleted() }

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
