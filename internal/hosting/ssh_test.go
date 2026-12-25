// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"golang.org/x/crypto/ssh"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/sshkey"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// newSSHKey returns a new Ed25519 public key as a .pub file has it.
func newSSHKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// deliver runs the sync job for events already taken.
func (h *harness) deliver(events []jobs.Event) {
	h.t.Helper()
	for _, e := range events {
		if err := h.svc.syncAccount(bg, e); err != nil {
			h.t.Fatalf("sync(%v): %v", e, err)
		}
	}
}

func codeOf(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return connect.CodeUnknown
}

func TestSSHKeys(t *testing.T) {
	h := newHarness(t)
	keys := sshKeyHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bob", "")
	h.sync()
	before, spec := h.object(node.String(), alice.GetId())
	if len(spec.GetSshKeys()) != 0 {
		t.Fatalf("keys before any: %v", spec.GetSshKeys())
	}

	// Without a public address there is no host to show yet.
	list, err := keys.ListSshKeys(h.owner, &hostingv1.ListSshKeysRequest{ProjectId: alice.GetId()})
	if err != nil || list.GetConnection().GetUser() != "alice" || list.GetConnection().GetHost() != "" || len(list.GetKeys()) != 0 {
		t.Fatalf("ListSshKeys = %v, %v", list, err)
	}
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{
		Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now,
	}); err != nil {
		t.Fatal(err)
	}

	// Options and the comment are dropped; the name is trimmed.
	laptop := newSSHKey(t)
	res, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{
		ProjectId: alice.GetId(), Name: "  Ada's laptop ", PublicKey: `command="sh" ` + laptop + " ada@laptop",
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := sshkey.Parse(laptop)
	k := res.GetKey()
	if k.GetName() != "Ada's laptop" || k.GetType() != "ssh-ed25519" || k.GetFingerprint() != parsed.Fingerprint ||
		k.GetProjectName() != "alice" || k.GetCreatedBy() != "Olive Owner" || k.GetCreatedAt() == nil {
		t.Errorf("added %v", k)
	}
	if d := h.auditDetails(audit.ActionSSHKeyAdded, "ssh_key"); d["project"] != "alice" || d["fingerprint"] != parsed.Fingerprint || d["name"] != "Ada's laptop" {
		t.Errorf("audit: %v", d)
	}
	got := h.events.take()
	if len(got) != 1 || got[0].Type != EventAccountChanged || got[0].Subject != alice.GetId() {
		t.Errorf("events = %v", got)
	}
	// The account's server gets the key alone, with its name.
	h.deliver(got)
	after, spec := h.object(node.String(), alice.GetId())
	if after.Generation != before.Generation+1 || len(spec.GetSshKeys()) != 1 {
		t.Fatalf("object: generation %d after %d, keys %v", after.Generation, before.Generation, spec.GetSshKeys())
	}
	if sk := spec.GetSshKeys()[0]; sk.GetType()+" "+sk.GetPublicKey() != laptop || sk.GetName() != "Ada's laptop" {
		t.Errorf("the account's key: %v", sk)
	}

	// The same key twice in a project is refused; another project may have it.
	if _, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: alice.GetId(), Name: "again", PublicKey: laptop}); codeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("the same key again: %v", err)
	}
	if _, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: bob.GetId(), Name: "laptop", PublicKey: laptop}); err != nil {
		t.Errorf("the key on another project: %v", err)
	}
	for name, req := range map[string]*hostingv1.AddSshKeyRequest{
		"not a key":         {ProjectId: alice.GetId(), Name: "x", PublicKey: "hello"},
		"no name":           {ProjectId: alice.GetId(), Name: " ", PublicKey: newSSHKey(t)},
		"a name with lines": {ProjectId: alice.GetId(), Name: "a\nb", PublicKey: newSSHKey(t)},
		"a bad project ID":  {ProjectId: "x", Name: "x", PublicKey: newSSHKey(t)},
	} {
		if _, err := keys.AddSshKey(h.owner, req); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}

	list, err = keys.ListSshKeys(h.owner, &hostingv1.ListSshKeysRequest{ProjectId: alice.GetId()})
	if err != nil || len(list.GetKeys()) != 1 || list.GetConnection().GetHost() != "203.0.113.10" ||
		list.GetConnection().GetPort() != 22 || len(list.GetConnection().GetHostKeys()) != 0 {
		t.Errorf("ListSshKeys = %v, %v", list, err)
	}
	// The port and host keys come from what the server reported.
	if _, err := h.st.Pool().Exec(bg, `UPDATE nodes SET facts = '{"sshPort": 2222, "sshHostKeys": ["ED25519 SHA256:abc"]}' WHERE id = $1`, node); err != nil {
		t.Fatal(err)
	}
	list, err = keys.ListSshKeys(h.owner, &hostingv1.ListSshKeysRequest{ProjectId: alice.GetId()})
	if c := list.GetConnection(); err != nil || c.GetPort() != 2222 || len(c.GetHostKeys()) != 1 || c.GetHostKeys()[0] != "ED25519 SHA256:abc" {
		t.Errorf("with the server's facts: %v, %v", c, err)
	}
	// A person's keys, on every project.
	mine, err := keys.ListSshKeys(h.owner, &hostingv1.ListSshKeysRequest{AddedBy: h.ownerID.String()})
	if err != nil || len(mine.GetKeys()) != 2 || mine.GetKeys()[0].GetProjectName() != "alice" ||
		mine.GetKeys()[1].GetProjectName() != "bob" || mine.GetConnection() != nil {
		t.Errorf("by person = %v, %v", mine, err)
	}
	for name, req := range map[string]*hostingv1.ListSshKeysRequest{
		"neither": {}, "both": {ProjectId: alice.GetId(), AddedBy: h.ownerID.String()}, "a bad user ID": {AddedBy: "x"},
	} {
		if _, err := keys.ListSshKeys(h.owner, req); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("list with %s: %v", name, err)
		}
	}

	// At most 20 keys a project.
	for i := 1; i < sshkey.MaxPerProject; i++ {
		if _, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: alice.GetId(), Name: "key", PublicKey: newSSHKey(t)}); err != nil {
			t.Fatalf("key %d: %v", i+1, err)
		}
	}
	if _, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: alice.GetId(), Name: "one more", PublicKey: newSSHKey(t)}); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("key %d: %v", sshkey.MaxPerProject+1, err)
	}

	// Removing a key takes it from the account's server.
	h.events.take()
	if _, err := keys.RemoveSshKey(h.owner, &hostingv1.RemoveSshKeyRequest{Id: k.GetId()}); err != nil {
		t.Fatal(err)
	}
	if d := h.auditDetails(audit.ActionSSHKeyRemoved, "ssh_key"); d["fingerprint"] != parsed.Fingerprint || d["project"] != "alice" {
		t.Errorf("audit: %v", d)
	}
	if got = h.events.take(); len(got) != 1 || got[0].Subject != alice.GetId() {
		t.Errorf("events = %v", got)
	}
	h.deliver(got)
	_, spec = h.object(node.String(), alice.GetId())
	if len(spec.GetSshKeys()) != sshkey.MaxPerProject-1 {
		t.Errorf("%d keys after the removal", len(spec.GetSshKeys()))
	}
	for _, sk := range spec.GetSshKeys() {
		if sk.GetType()+" "+sk.GetPublicKey() == laptop {
			t.Error("the removed key is still there")
		}
	}
	if _, err := keys.RemoveSshKey(h.owner, &hostingv1.RemoveSshKeyRequest{Id: k.GetId()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("removed twice: %v", err)
	}

	// A removed project has no keys to list or add.
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: bob.GetId()}); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.ListSshKeys(h.owner, &hostingv1.ListSshKeysRequest{ProjectId: bob.GetId()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("list on a removed project: %v", err)
	}
	if _, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: bob.GetId(), Name: "x", PublicKey: newSSHKey(t)}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("add on a removed project: %v", err)
	}
	if mine, _ := keys.ListSshKeys(h.owner, &hostingv1.ListSshKeysRequest{AddedBy: h.ownerID.String()}); len(mine.GetKeys()) != sshkey.MaxPerProject-1 {
		t.Errorf("a removed project's keys are listed: %d", len(mine.GetKeys()))
	}
}
