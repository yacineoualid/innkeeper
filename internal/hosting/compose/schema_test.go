// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/compose-spec/compose-go/v2/schema"
)

// schemaKeys returns the keys of the file's top level and of a service, as
// the format's schema has them.
func schemaKeys(t *testing.T) (top, service []string) {
	t.Helper()
	type part struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	var s struct {
		part
		Defs map[string]part `json:"$defs"`
	}
	if err := json.Unmarshal([]byte(schema.Schema), &s); err != nil {
		t.Fatal(err)
	}
	for _, def := range []string{"service", "container_spec", "workload_spec"} {
		service = append(service, slices.Collect(maps.Keys(s.Defs[def].Properties))...)
	}
	return slices.Sorted(maps.Keys(s.Properties)), service
}
