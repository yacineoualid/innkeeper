// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// desiredFile holds the node's desired state, so the agent keeps applying
// it while the control plane is unreachable (ADR-0013).
const desiredFile = "desired.json"

// key names an object.
type key struct {
	Kind string
	ID   string
}

func keyOf(o *agentv1.DesiredObject) key { return key{Kind: o.GetKind(), ID: o.GetId()} }

func (k key) String() string { return k.Kind + "/" + k.ID }

// entry is an object in the desired state. A deleted object stays until it
// is removed from the node.
type entry struct {
	obj *agentv1.DesiredObject
	// stale marks an object that a replacement under way has not named
	// yet; it is removed when the replacement ends.
	stale bool
}

// desired is the node's desired state, saved in the state directory.
type desired struct {
	mu        sync.Mutex
	path      string
	node      uuid.UUID
	revision  int64
	replacing bool
	// keeping has what a replacement under way does not name stay on the
	// server.
	keeping bool
	objects map[key]entry
	// left are the objects that stayed so, until takeLeft.
	left []key
}

type desiredJSON struct {
	NodeID    string            `json:"node_id"`
	Revision  int64             `json:"revision"`
	Replacing bool              `json:"replacing,omitempty"`
	Keeping   bool              `json:"keeping,omitempty"`
	Objects   []json.RawMessage `json:"objects"`
	Stale     []string          `json:"stale,omitempty"`
}

// loadDesired reads the desired state saved for node. A missing file, or
// one saved for another node (the server joined again), gives an empty
// state: the objects of another node are left as they are on the server.
func loadDesired(dir string, node uuid.UUID) (*desired, error) {
	d := &desired{path: filepath.Join(dir, desiredFile), node: node, objects: map[key]entry{}}
	b, err := os.ReadFile(d.path) //nolint:gosec // the agent's own state directory
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, fmt.Errorf("read the desired state: %w", err)
	}
	var f desiredJSON
	if err := json.Unmarshal(b, &f); err != nil {
		return d, fmt.Errorf("%s: %w", desiredFile, err)
	}
	if f.NodeID != node.String() {
		return d, errOtherNode
	}
	for _, raw := range f.Objects {
		o := &agentv1.DesiredObject{}
		if err := protojson.Unmarshal(raw, o); err != nil {
			return &desired{path: d.path, node: node, objects: map[key]entry{}}, fmt.Errorf("%s: %w", desiredFile, err)
		}
		d.objects[keyOf(o)] = entry{obj: o, stale: slices.Contains(f.Stale, keyOf(o).String())}
	}
	d.revision = f.Revision
	d.replacing, d.keeping = f.Replacing, f.Keeping
	return d, nil
}

// errOtherNode says the saved desired state belongs to another node.
var errOtherNode = errors.New("the saved desired state belongs to the node this server was before it joined again; " +
	"its objects are left as they are")

// save writes the desired state. The caller holds d.mu.
func (d *desired) save() error {
	f := desiredJSON{NodeID: d.node.String(), Revision: d.revision, Replacing: d.replacing, Keeping: d.keeping, Objects: []json.RawMessage{}}
	keys := make([]key, 0, len(d.objects))
	for k := range d.objects {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if c := compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return compare(a.ID, b.ID)
	})
	for _, k := range keys {
		e := d.objects[k]
		raw, err := protojson.Marshal(e.obj)
		if err != nil {
			return err
		}
		f.Objects = append(f.Objects, raw)
		if e.stale {
			f.Stale = append(f.Stale, k.String())
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(d.path, b)
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Revision returns the revision of the saved desired state.
func (d *desired) Revision() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.revision
}

// apply takes in a message from the control plane and saves the result.
// It returns the objects to reconcile. With an error, the state is applied
// in memory but not saved, and must not be acknowledged.
func (d *desired) apply(m *agentv1.DesiredState) ([]key, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var changed []key
	if m.GetReplace() {
		d.replacing, d.keeping = true, m.GetKeepOthers()
		for k, e := range d.objects {
			e.stale = true
			d.objects[k] = e
		}
	}
	for _, o := range m.GetObjects() {
		k := keyOf(o)
		if old, ok := d.objects[k]; ok && !old.stale && old.obj.GetGeneration() > o.GetGeneration() {
			continue
		}
		d.objects[k] = entry{obj: o}
		changed = append(changed, k)
	}
	if m.GetSynced() && d.replacing {
		// What the replacement did not name is no longer wanted here, or not
		// known to a control plane that is older than it.
		for k, e := range d.objects {
			if e.stale && d.keeping {
				delete(d.objects, k)
				d.left = append(d.left, k)
			} else if e.stale {
				gone := proto.CloneOf(e.obj)
				gone.Deleted = true
				d.objects[k] = entry{obj: gone}
				changed = append(changed, k)
			}
		}
		d.replacing, d.keeping = false, false
	}
	d.revision = m.GetRevision()
	return changed, d.save()
}

// takeLeft returns what stayed on the server without being managed any longer.
func (d *desired) takeLeft() []key {
	d.mu.Lock()
	defer d.mu.Unlock()
	left := d.left
	d.left = nil
	return left
}

// get returns an object, or nil.
func (d *desired) get(k key) *agentv1.DesiredObject {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e, ok := d.objects[k]; ok {
		return e.obj
	}
	return nil
}

// ofKind returns the objects of a kind, deleted ones included.
func (d *desired) ofKind(kind string) []*agentv1.DesiredObject {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []*agentv1.DesiredObject
	for k, e := range d.objects {
		if k.Kind == kind {
			out = append(out, e.obj)
		}
	}
	return out
}

// keys returns every object's key.
func (d *desired) keys() []key {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]key, 0, len(d.objects))
	for k := range d.objects {
		out = append(out, k)
	}
	return out
}

// forget drops a deleted object once it is removed from the node, unless a
// newer version arrived meanwhile.
func (d *desired) forget(k key, generation int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.objects[k]
	if !ok || !e.obj.GetDeleted() || e.obj.GetGeneration() != generation {
		return nil
	}
	delete(d.objects, k)
	return d.save()
}
