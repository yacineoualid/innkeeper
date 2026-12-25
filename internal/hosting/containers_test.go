// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestContainerAppServiceAccessRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_containers_proto.Services().ByName("ContainerAppService").Methods()
	tests := map[string]auth.Rule{
		"ListContainerApps":     {Permission: auth.PermHostingRead},
		"CheckComposeFile":      {Permission: auth.PermHostingManage},
		"CreateContainerApp":    {Permission: auth.PermHostingManage},
		"UpdateContainerApp":    {Permission: auth.PermHostingManage},
		"RemoveContainerApp":    {Permission: auth.PermHostingManage},
		"StartContainerApp":     {Permission: auth.PermHostingManage},
		"StopContainerApp":      {Permission: auth.PermHostingManage},
		"RestartContainerApp":   {Permission: auth.PermHostingManage},
		"UpdateContainerImages": {Permission: auth.PermHostingManage},
		"ReadContainerLog":      {Permission: auth.PermHostingRead},
		"ReadVolumeSizes":       {Permission: auth.PermHostingRead},
		"SetRegistryLogin":      {Permission: auth.PermHostingManage},
		"RemoveRegistryLogin":   {Permission: auth.PermHostingManage},
	}
	if methods.Len() != len(tests) {
		t.Errorf("ContainerAppService has %d methods, the test knows %d", methods.Len(), len(tests))
	}
	for name, want := range tests {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(name))); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

const shopFile = `
services:
  web:
    image: ghcr.io/example/shop:2
    container_name: shop
    ports: ["8080:80"]
    environment:
      DATABASE_URL: postgres://shop:${DB_PASSWORD}@db/shop
      SITE: ${SITE}
    volumes: ["./config:/etc/shop:ro"]
    depends_on: [db]
  db:
    image: postgres:16
    expose: ["5432"]
    environment: {POSTGRES_PASSWORD: "${DB_PASSWORD}"}
    volumes: ["data:/var/lib/postgresql/data"]
volumes: {data: }
`

func setting(name, value string) *hostingv1.VariableInput {
	return &hostingv1.VariableInput{Name: name, Value: value}
}

func secret(name, value string) *hostingv1.VariableInput {
	return &hostingv1.VariableInput{Name: name, Value: value, Secret: true}
}

// appObject returns the app's object in its server's desired state.
func (h *harness) appObject(node uuid.UUID, id string) (db.NodeObject, *agentv1.ContainerAppSpec) {
	h.t.Helper()
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: container.Kind, ObjectID: uuid.MustParse(id)})
	if err != nil {
		h.t.Fatalf("the container app's object: %v", err)
	}
	spec := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(o.Spec, spec); err != nil {
		h.t.Fatal(err)
	}
	return o, spec.GetContainerApp()
}

// confirm has the server confirm that it removed an app.
func (h *harness) confirm(id string) {
	h.t.Helper()
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		return h.svc.containerAppDeleted(bg, q, uuid.MustParse(id), h.now)
	}); err != nil {
		h.t.Fatal(err)
	}
}

// ports are the server's ports of an app's services, as service:port=port.
func ports(services []*hostingv1.ComposeService) string {
	var out []string
	for _, s := range services {
		for _, p := range s.GetPorts() {
			out = append(out, s.GetName()+":"+strconv.Itoa(int(p.GetContainerPort()))+"="+strconv.Itoa(int(p.GetPort())))
		}
	}
	return strings.Join(out, " ")
}

func TestContainerApps(t *testing.T) {
	h := newHarness(t)
	apps := containerHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bob", "")
	h.sync()
	// A web app of slice 6 has the first port.
	if _, err := (processHandler{h.svc}).CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
		ProjectId: alice.GetId(), Name: "api", Kind: hostingv1.ProcessKind_PROCESS_KIND_WEB,
		Settings: &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()},
	}); err != nil {
		t.Fatal(err)
	}
	create := func(project, name, file string, set ...*hostingv1.VariableInput) (*hostingv1.ContainerApp, error) {
		res, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{ProjectId: project, Name: name, File: file, SetVariables: set})
		return res.GetApp(), err
	}

	shop, err := create(alice.GetId(), "shop", shopFile, secret("DB_PASSWORD", "hunter2"), setting("SITE", "shop.example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if got := ports(shop.GetServices()); got != "db:5432=20001 web:80=20002" {
		t.Errorf("ports %s", got)
	}
	web, dbs := shop.GetServices()[1], shop.GetServices()[0]
	if web.GetImage() != "ghcr.io/example/shop:2" || dbs.GetImage() != "docker.io/library/postgres:16" ||
		!slices.Equal(dbs.GetVolumes(), []string{"data"}) || !slices.Equal(web.GetFolders(), []string{"config"}) {
		t.Errorf("services %v", shop.GetServices())
	}
	if len(shop.GetFindings()) != 2 || shop.GetFile() != shopFile || shop.GetState() != hostingv1.ProcessState_PROCESS_STATE_WAITING {
		t.Errorf("app %v", shop)
	}
	if v := shop.GetVariables(); len(v) != 2 || v[0].GetName() != "DB_PASSWORD" || !v[0].GetSecret() || v[0].GetValue() != "" ||
		v[1].GetSecret() || v[1].GetValue() != "shop.example.org" {
		t.Errorf("variables %v", v)
	}
	if d := h.auditDetails(audit.ActionContainerAppCreated, "container_app"); d["project"] != "alice" || d["name"] != "shop" ||
		d["secrets_set"] != "DB_PASSWORD" || d["variables_set"] != "SITE" || !strings.Contains(d["services"], "web (ghcr.io/example/shop:2)") {
		t.Errorf("audit %v", d)
	}

	// What the server gets: sealed, with the project's range and network.
	h.sync()
	o, spec := h.appObject(node, shop.GetId())
	if spec.GetAccount() != "alice" || spec.GetUid() != alice.GetUid() || spec.GetName() != "shop" || spec.GetNetwork() != 1 ||
		spec.GetIdBase() != 1_000_000_000 || spec.GetIdCount() != 65536 || !slices.Equal(spec.GetVolumes(), []string{"data"}) ||
		spec.GetServices()[0].GetPorts()[0].GetPort() != process.FirstPort+1 {
		t.Errorf("spec %v", spec)
	}
	if bytes.Contains(o.Spec, []byte("hunter2")) {
		t.Error("a secret in the clear in the desired state")
	}
	parts := spec.GetServices()[1].GetEnvironment()[0].GetParts()
	if len(parts) != 3 || parts[0].GetValue() != "postgres://shop:" || parts[2].GetValue() != "@db/shop" {
		t.Fatalf("parts %v", parts)
	}
	if plain, err := h.keyring.Open(parts[1].GetSealed(), parts[1].GetAad()); err != nil || string(plain) != "hunter2" {
		t.Errorf("the sealed secret: %q, %v", plain, err)
	}
	// Nor in the table.
	row, err := h.st.Queries().GetContainerApp(bg, uuid.MustParse(shop.GetId()))
	if err != nil || bytes.Contains(row.Services, []byte("hunter2")) || strings.Contains(row.File, "hunter2") {
		t.Errorf("a secret in the clear in the table, or %v", err)
	}

	// Another project: its own range and network numbers, the server's next
	// ports.
	other, err := create(bob.GetId(), "shop", "services: {a: {image: nginx, ports: [80]}}")
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.appObject(node, other.GetId()); spec.GetIdBase() != 1_000_065_536 || spec.GetNetwork() != 1 || ports(other.GetServices()) != "a:80=20003" {
		t.Errorf("another project's %v", spec)
	}
	second, err := create(alice.GetId(), "blog", "services: {a: {image: ghost, ports: [2368]}}")
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.appObject(node, second.GetId()); spec.GetIdBase() != 1_000_000_000 || spec.GetNetwork() != 2 {
		t.Errorf("the project's second app: %v", spec)
	}

	// A changed file: ports that stay keep their number, one that goes is
	// free, a new one gets the next.
	file := strings.Replace(strings.Replace(shopFile, `expose: ["5432"]`, "", 1), `["8080:80"]`, `["8080:80", 9000]`, 1)
	res, err := apps.UpdateContainerApp(h.owner, &hostingv1.UpdateContainerAppRequest{
		Id: shop.GetId(), File: file, SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "changed")}, RemoveVariables: []string{"SITE"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ports(res.GetApp().GetServices()); got != "web:80=20002 web:9000=20005" {
		t.Errorf("ports after the change: %s", got)
	}
	if v := res.GetApp().GetVariables(); len(v) != 1 || v[0].GetName() != "DB_PASSWORD" {
		t.Errorf("variables after the change: %v", v)
	}
	if d := h.auditDetails(audit.ActionContainerAppUpdated, "container_app"); d["secrets_set"] != "DB_PASSWORD" || d["variables_removed"] != "SITE" {
		t.Errorf("audit %v", d)
	}
	h.sync()
	o2, spec := h.appObject(node, shop.GetId())
	if o2.Generation <= o.Generation {
		t.Error("the change raised no generation")
	}
	sealed := spec.GetServices()[0].GetEnvironment()[0].GetParts()[0]
	if plain, err := h.keyring.Open(sealed.GetSealed(), sealed.GetAad()); err != nil || string(plain) != "changed" {
		t.Errorf("the changed secret: %q, %v", plain, err)
	}
	third, err := create(alice.GetId(), "third", "services: {a: {image: nginx, ports: [80]}}")
	if err != nil || ports(third.GetServices()) != "a:80=20001" {
		t.Errorf("the freed port: %v, %v", third, err)
	}
	h.sync()

	// A refused file changes nothing.
	for name, tc := range map[string]struct {
		file, want string
		set        []*hostingv1.VariableInput
	}{
		"a privileged service": {file: "services: {a: {image: x, privileged: true}}", want: "a, privileged: a container never gets"},
		"a secret elsewhere":   {file: "services: {a: {image: x, command: '${DB_PASSWORD}'}}", want: "a, command: the secret DB_PASSWORD"},
		"many reasons":         {file: "services: {a: {image: x, privileged: true, pid: host, ipc: host, build: ., cap_add: [ALL]}}", want: "and 2 more"},
		"a bad variable":       {file: shopFile, want: "a variable's name has letters", set: []*hostingv1.VariableInput{setting("1X", "x")}},
		"an empty secret":      {file: shopFile, want: "a secret needs a value", set: []*hostingv1.VariableInput{secret("X", "")}},
		"too large":            {file: "services: {a: {image: x, environment: {A: '" + strings.Repeat("$X", 20) + "', B: '" + strings.Repeat("$Y", 20) + "'}}}", want: "too large", set: []*hostingv1.VariableInput{setting("X", strings.Repeat("x", 32<<10)), setting("Y", strings.Repeat("y", 32<<10))}},
	} {
		_, err := apps.UpdateContainerApp(h.owner, &hostingv1.UpdateContainerAppRequest{Id: shop.GetId(), File: tc.file, SetVariables: tc.set})
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(h.events.take()) != 0 {
		t.Error("a refused change published an event")
	}
	for name, err := range map[string]error{
		"a name twice":  func() error { _, err := create(alice.GetId(), "shop", shopFile); return err }(),
		"a bad name":    func() error { _, err := create(alice.GetId(), "Shop", shopFile); return err }(),
		"no project":    func() error { _, err := create(uuid.NewString(), "x1", shopFile); return err }(),
		"a refused app": func() error { _, err := create(alice.GetId(), "x1", "services: {a: {image: x, build: .}}"); return err }(),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	list, err := apps.ListContainerApps(h.owner, &hostingv1.ListContainerAppsRequest{ProjectId: alice.GetId()})
	if err != nil || len(list.GetApps()) != 3 {
		t.Fatalf("%d apps, %v", len(list.GetApps()), err)
	}

	// Removed: a tombstone that says what goes, and the ports, the name and
	// the network stay taken until the server confirms.
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: shop.GetId(), DeleteVolumes: true}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if o, spec := h.appObject(node, shop.GetId()); !o.Deleted || !spec.GetDeleteVolumes() || spec.GetName() != "shop" {
		t.Errorf("the tombstone: deleted %v, %v", o.Deleted, spec)
	}
	if d := h.auditDetails(audit.ActionContainerAppRemoved, "container_app"); d["name"] != "shop" || d["volumes_deleted"] != "true" {
		t.Errorf("audit %v", d)
	}
	if _, err := create(alice.GetId(), "shop", shopFile, secret("DB_PASSWORD", "x")); codeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("a name while the old app is being removed: %v", err)
	}
	h.confirm(shop.GetId())
	row, err = h.st.Queries().GetContainerApp(bg, uuid.MustParse(shop.GetId()))
	if err != nil || row.File != "" || len(row.Services) != 0 {
		t.Errorf("what is left of a deleted app: %v, %v", row, err)
	}
	if v, err := h.st.Queries().ListContainerAppVariables(bg, uuid.MustParse(shop.GetId())); err != nil || len(v) != 0 {
		t.Errorf("a deleted app's variables: %v, %v", v, err)
	}
	fresh, err := create(alice.GetId(), "shop", shopFile, secret("DB_PASSWORD", "x"))
	if err != nil || ports(fresh.GetServices()) != "db:5432=20002 web:80=20005" {
		t.Fatalf("a new app of the same name: %v, %v", fresh, err)
	}
	h.sync()
	if _, spec := h.appObject(node, fresh.GetId()); spec.GetNetwork() != 1 {
		t.Errorf("network %d", spec.GetNetwork())
	}
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: shop.GetId()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("removing it twice: %v", err)
	}

	// A project may have 10.
	for i := 3; i < container.MaxPerProject; i++ {
		if _, err := create(alice.GetId(), "app"+strconv.Itoa(i), "services: {a: {image: x}}"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := create(alice.GetId(), "one-more", "services: {a: {image: x}}"); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("an 11th: %v", err)
	}
	h.sync()

	// The project's removal takes its apps, with their volumes; its range
	// stays taken until the server confirms.
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: second.GetId()}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: alice.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	for _, id := range []string{fresh.GetId(), second.GetId()} {
		if o, spec := h.appObject(node, id); !o.Deleted || !spec.GetDeleteVolumes() {
			t.Errorf("the removed project's app: deleted %v, %v", o.Deleted, spec)
		}
	}
	carol := h.mustCreate("carol", "")
	h.sync()
	app, err := create(carol.GetId(), "a1", "services: {a: {image: x}}")
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.appObject(node, app.GetId()); spec.GetIdBase() != 1_000_131_072 {
		t.Errorf("carol's range starts at %d", spec.GetIdBase())
	}
}

func TestCheckComposeFile(t *testing.T) {
	h := newHarness(t)
	apps := containerHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bob", "")
	h.sync()
	res, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
		ProjectId: alice.GetId(), Name: "shop", File: shopFile, SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "hunter2")},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetApp().GetId()
	check := func(req *hostingv1.CheckComposeFileRequest) *hostingv1.CheckComposeFileResponse {
		t.Helper()
		req.ProjectId = alice.GetId()
		res, err := apps.CheckComposeFile(h.owner, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	refused := func(res *hostingv1.CheckComposeFileResponse) (out []string) {
		for _, f := range res.GetFindings() {
			if f.GetKind() == hostingv1.ComposeFindingKind_COMPOSE_FINDING_KIND_REFUSED {
				out = append(out, f.GetMessage())
			}
		}
		return out
	}

	// For a new app, with a variable that has no value yet.
	r := check(&hostingv1.CheckComposeFileRequest{File: "services: {a: {image: 'x:${TAG:?choose a tag}', ports: [80]}}"})
	if got := refused(r); len(got) != 1 || !strings.Contains(got[0], "choose a tag") || len(r.GetVariables()) != 1 || !r.GetVariables()[0].GetRequired() ||
		r.GetVariables()[0].GetSet() || ports(r.GetServices()) != "a:80=0" {
		t.Errorf("a missing variable: %v", r)
	}
	// A secret counts without its value.
	r = check(&hostingv1.CheckComposeFileRequest{File: shopFile, SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "")}})
	if len(refused(r)) != 0 || !r.GetVariables()[0].GetSecret() || !r.GetVariables()[0].GetSet() {
		t.Errorf("a secret to be: %v", r)
	}
	// For an app, its saved variables count, unless they are removed.
	file := "services: {a: {image: x, environment: {P: '${DB_PASSWORD:?}'}}}"
	if r = check(&hostingv1.CheckComposeFileRequest{File: file, AppId: id}); len(refused(r)) != 0 {
		t.Errorf("a saved secret: %v", r)
	}
	if r = check(&hostingv1.CheckComposeFileRequest{File: file, AppId: id, RemoveVariables: []string{"DB_PASSWORD"}}); len(refused(r)) != 1 {
		t.Errorf("a removed secret: %v", r)
	}
	// Nothing is saved, and no value is shown.
	if v, err := h.st.Queries().ListContainerAppVariables(bg, uuid.MustParse(id)); err != nil || len(v) != 1 {
		t.Errorf("variables after the checks: %v, %v", v, err)
	}
	if strings.Contains(r.String(), "hunter2") {
		t.Error("a check shows a secret")
	}
	// Another project's app is not found.
	if _, err := apps.CheckComposeFile(h.owner, &hostingv1.CheckComposeFileRequest{ProjectId: bob.GetId(), AppId: id, File: file}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("another project's app: %v", err)
	}
	if _, err := apps.CheckComposeFile(h.owner, &hostingv1.CheckComposeFileRequest{ProjectId: uuid.NewString(), File: file}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("no project: %v", err)
	}
}

func TestRegistryLogins(t *testing.T) {
	h := newHarness(t)
	apps := containerHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	create := func(name, image string) string {
		t.Helper()
		res, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
			ProjectId: alice.GetId(), Name: name, File: "services: {a: {image: '" + image + "'}}",
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetApp().GetId()
	}
	ghcr, hub := create("one", "ghcr.io/me/app"), create("two", "postgres:16")
	h.sync()
	set := func(server, user, password string) error {
		_, err := apps.SetRegistryLogin(h.owner, &hostingv1.SetRegistryLoginRequest{ProjectId: alice.GetId(), Server: server, Username: user, Password: password})
		return err
	}
	if err := set("https://GHCR.io/", "me", "token-1"); err != nil {
		t.Fatal(err)
	}
	if d := h.auditDetails(audit.ActionRegistryLoginSet, "hosting_account"); d["registry"] != "ghcr.io" || d["username"] != "me" || len(d) != 3 {
		t.Errorf("audit %v", d)
	}
	// Only the app with an image from there gets it.
	if e := h.events.take(); len(e) != 1 || e[0].Subject != ghcr {
		t.Errorf("events %v", e)
	} else if err := h.svc.syncContainerApp(bg, e[0]); err != nil {
		t.Fatal(err)
	}
	o, spec := h.appObject(node, ghcr)
	if l := spec.GetRegistryLogins(); len(l) != 1 || l[0].GetServer() != "ghcr.io" || l[0].GetUsername() != "me" {
		t.Fatalf("logins %v", l)
	}
	if bytes.Contains(o.Spec, []byte("token-1")) {
		t.Error("a password in the clear in the desired state")
	}
	p := spec.GetRegistryLogins()[0].GetPassword()
	if plain, err := h.keyring.Open(p.GetSealed(), p.GetAad()); err != nil || string(plain) != "token-1" {
		t.Errorf("the sealed password: %q, %v", plain, err)
	}
	if _, spec := h.appObject(node, hub); len(spec.GetRegistryLogins()) != 0 {
		t.Errorf("a login for another registry: %v", spec.GetRegistryLogins())
	}
	if err := set("index.docker.io", "me", "hub-token"); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.appObject(node, hub); len(spec.GetRegistryLogins()) != 1 || spec.GetRegistryLogins()[0].GetServer() != container.Docker {
		t.Errorf("Docker Hub's login: %v", spec.GetRegistryLogins())
	}

	// Shown without passwords; set again in place.
	if err := set("ghcr.io", "you", "token-2"); err != nil {
		t.Fatal(err)
	}
	list, err := apps.ListContainerApps(h.owner, &hostingv1.ListContainerAppsRequest{ProjectId: alice.GetId()})
	if err != nil || len(list.GetRegistryLogins()) != 2 || list.GetRegistryLogins()[1].GetUsername() != "you" || strings.Contains(list.String(), "token") {
		t.Errorf("list %v, %v", list, err)
	}
	for name, err := range map[string]error{
		"no registry": set("library", "me", "x"),
		"no user":     set("ghcr.io", "", "x"),
		"no password": set("ghcr.io", "me", ""),
		"two lines":   set("ghcr.io", "me", "a\nb"),
		"plain HTTP":  set("http://ghcr.io", "me", "x"),
		"not there": func() error {
			_, err := apps.RemoveRegistryLogin(h.owner, &hostingv1.RemoveRegistryLoginRequest{ProjectId: alice.GetId(), Server: "quay.io"})
			return err
		}(),
		"no such project": func() error {
			_, err := apps.RemoveRegistryLogin(h.owner, &hostingv1.RemoveRegistryLoginRequest{ProjectId: uuid.NewString(), Server: "ghcr.io"})
			return err
		}(),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	h.sync()
	if _, err := apps.RemoveRegistryLogin(h.owner, &hostingv1.RemoveRegistryLoginRequest{ProjectId: alice.GetId(), Server: "ghcr.io"}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.appObject(node, ghcr); len(spec.GetRegistryLogins()) != 0 {
		t.Errorf("a removed login: %v", spec.GetRegistryLogins())
	}
	for i := 1; i < container.MaxLogins; i++ {
		if err := set("r"+strconv.Itoa(i)+".example.com", "me", "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := set("one-more.example.com", "me", "x"); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("a 21st login: %v", err)
	}

	// They go with the project.
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: alice.GetId()}); err != nil {
		t.Fatal(err)
	}
	if l, err := h.st.Queries().ListRegistryLogins(bg, uuid.MustParse(alice.GetId())); err != nil || len(l) != 0 {
		t.Errorf("a removed project's logins: %v, %v", l, err)
	}
}

// TestContainerAppNeverPlaced removes an app before its server had it.
func TestContainerAppNeverPlaced(t *testing.T) {
	h := newHarness(t)
	apps := containerHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	res, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
		ProjectId: alice.GetId(), Name: "shop", File: shopFile, SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "x")},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.events.take()
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: res.GetApp().GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	row, err := h.st.Queries().GetContainerApp(bg, uuid.MustParse(res.GetApp().GetId()))
	if err != nil || row.DeletedAt == nil {
		t.Errorf("deleted %v, %v", row.DeletedAt, err)
	}
	used, err := h.st.Queries().UsedPorts(bg, row.NodeID)
	if err != nil || len(used) != 0 {
		t.Errorf("ports %v, %v", used, err)
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		_, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: row.NodeID, Kind: container.Kind, ObjectID: row.ID})
		return err
	}); !store.IsNotFound(err) {
		t.Errorf("an object of an app that was never placed: %v", err)
	}
}

// TestContainerAppControls: a stop is part of the desired state, the
// services' states are what the server last said, and restarts, output and
// sizes are asked of the server.
func TestContainerAppControls(t *testing.T) {
	h := newHarness(t)
	apps := containerHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := apps.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
		ProjectId: alice.GetId(), Name: "shop", File: shopFile,
		SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "hunter2"), setting("SITE", "x")},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetApp().GetId()
	h.sync()
	type status = agentv1.ContainerServiceStatus
	report := func(generation int64, state string, services ...*status) *hostingv1.ContainerApp {
		t.Helper()
		b, err := proto.Marshal(&agentv1.ContainerAppReport{Services: services})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: generation, State: state, Now: h.now, NodeID: node, Kind: container.Kind, ObjectID: uuid.MustParse(id), Report: b,
		}); err != nil {
			t.Fatal(err)
		}
		list, err := apps.ListContainerApps(h.owner, &hostingv1.ListContainerAppsRequest{ProjectId: alice.GetId()})
		if err != nil || len(list.GetApps()) != 1 {
			t.Fatalf("list %v, %v", list, err)
		}
		return list.GetApps()[0]
	}
	states := func(a *hostingv1.ContainerApp) string {
		var out []string
		for _, s := range a.GetServices() {
			out = append(out, s.GetName()+" "+strings.TrimPrefix(s.GetState().String(), "CONTAINER_SERVICE_STATE_")+" "+s.GetMessage())
		}
		return strings.Join(out, "; ")
	}

	// A service that the server did not name has no state yet.
	first, _ := h.appObject(node, id)
	a := report(first.Generation, "degraded", &status{Name: "web", State: agentv1.ContainerServiceStatus_STATE_WAITING, Message: "it waits for db"}, &status{Name: "old"})
	if got := states(a); got != "db UNSPECIFIED ; web WAITING it waits for db" {
		t.Errorf("states %q", got)
	}
	// Every state of the agent's is one of the API's.
	for n, name := range agentv1.ContainerServiceStatus_State_name {
		if want := "CONTAINER_SERVICE_" + name; serviceStates[agentv1.ContainerServiceStatus_State(n)].String() != want {
			t.Errorf("%s is shown as %s", name, serviceStates[agentv1.ContainerServiceStatus_State(n)])
		}
	}

	// So is every state of an update; the images show with their services.
	for n, name := range agentv1.ImageUpdate_State_name {
		if want := "IMAGE_UPDATE_" + name; updateStates[agentv1.ImageUpdate_State(n)].String() != want {
			t.Errorf("%s is shown as %s", name, updateStates[agentv1.ImageUpdate_State(n)])
		}
	}
	made := timestamppb.New(h.now)
	b, err := proto.Marshal(&agentv1.ContainerAppReport{
		Services:    []*status{{Name: "db", ImageDigest: "sha256:ab", ImageCreatedAt: made}},
		ImageUpdate: &agentv1.ImageUpdate{State: agentv1.ImageUpdate_STATE_DONE, At: made, Services: []string{"db"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	shown := &hostingv1.ContainerApp{Services: []*hostingv1.ComposeService{{Name: "db"}, {Name: "web"}}}
	showReport(shown, b)
	if s, u := shown.GetServices()[0], shown.GetImageUpdate(); s.GetImageDigest() != "sha256:ab" || !proto.Equal(s.GetImageCreatedAt(), made) ||
		u.GetState() != hostingv1.ImageUpdateState_IMAGE_UPDATE_STATE_DONE || !slices.Equal(u.GetServices(), []string{"db"}) || !proto.Equal(u.GetAt(), made) {
		t.Errorf("shown %v", shown)
	}

	stopped, err := apps.StopContainerApp(h.owner, &hostingv1.StopContainerAppRequest{Id: id})
	if err != nil || !stopped.GetApp().GetStopped() || stopped.GetApp().GetState() != hostingv1.ProcessState_PROCESS_STATE_APPLYING {
		t.Fatalf("stop: %v, %v", stopped, err)
	}
	h.sync()
	if o, spec := h.appObject(node, id); !spec.GetStopped() || o.Generation != first.Generation+1 || len(spec.GetServices()) != 2 {
		t.Errorf("spec %v, generation %d", spec, o.Generation)
	}
	if a := report(first.Generation+1, "degraded", &status{Name: "db", State: agentv1.ContainerServiceStatus_STATE_RUNNING}); a.GetState() != hostingv1.ProcessState_PROCESS_STATE_DEGRADED {
		t.Errorf("while it stops: %v", a.GetState())
	}
	a = report(first.Generation+1, "ready", &status{Name: "db", State: agentv1.ContainerServiceStatus_STATE_STOPPED}, &status{Name: "web", State: agentv1.ContainerServiceStatus_STATE_STOPPED})
	if a.GetState() != hostingv1.ProcessState_PROCESS_STATE_STOPPED || states(a) != "db STOPPED ; web STOPPED " {
		t.Errorf("stopped: %v, %q", a.GetState(), states(a))
	}
	if d := h.auditDetails(audit.ActionContainerAppStopped, "container_app"); d["name"] != "shop" || d["project"] != "alice" {
		t.Errorf("audit %v", d)
	}
	// Again changes nothing; a new file leaves it stopped.
	if _, err := apps.StopContainerApp(h.owner, &hostingv1.StopContainerAppRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.UpdateContainerApp(h.owner, &hostingv1.UpdateContainerAppRequest{Id: id, File: shopFile}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if o, spec := h.appObject(node, id); !spec.GetStopped() || o.Generation != first.Generation+2 {
		t.Errorf("changed while stopped: %v, generation %d", spec.GetStopped(), o.Generation)
	}
	if _, err := apps.RestartContainerApp(h.owner, &hostingv1.RestartContainerAppRequest{Id: id}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "start it instead") {
		t.Errorf("restarting a stopped app: %v", err)
	}
	if _, err := apps.UpdateContainerImages(h.owner, &hostingv1.UpdateContainerImagesRequest{Id: id}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "start it first") {
		t.Errorf("updating a stopped app's images: %v", err)
	}
	if started, err := apps.StartContainerApp(h.owner, &hostingv1.StartContainerAppRequest{Id: id}); err != nil || started.GetApp().GetStopped() {
		t.Fatalf("start: %v, %v", started, err)
	}
	h.sync()
	if _, spec := h.appObject(node, id); spec.GetStopped() {
		t.Error("still stopped in the desired state")
	}
	if d := h.auditDetails(audit.ActionContainerAppStarted, "container_app"); d["name"] != "shop" {
		t.Errorf("audit %v", d)
	}

	// Checked first, then asked of the server; the test's has no stream.
	restart := func(id, service string) error {
		_, err := apps.RestartContainerApp(h.owner, &hostingv1.RestartContainerAppRequest{Id: id, Service: service})
		return err
	}
	read := func(id, service string, lines uint32) error {
		_, err := apps.ReadContainerLog(h.owner, &hostingv1.ReadContainerLogRequest{Id: id, Service: service, Lines: lines})
		return err
	}
	sizes := func(id string) error {
		_, err := apps.ReadVolumeSizes(h.owner, &hostingv1.ReadVolumeSizesRequest{Id: id})
		return err
	}
	update := func(id string) error {
		_, err := apps.UpdateContainerImages(h.owner, &hostingv1.UpdateContainerImagesRequest{Id: id})
		return err
	}
	stop := func(id string) error {
		_, err := apps.StopContainerApp(h.owner, &hostingv1.StopContainerAppRequest{Id: id})
		return err
	}
	const offline, invalid, missing = connect.CodeFailedPrecondition, connect.CodeInvalidArgument, connect.CodeNotFound
	for name, tc := range map[string]struct {
		err  error
		code connect.Code
	}{
		"restart, offline":           {restart(id, ""), offline},
		"restart a service, offline": {restart(id, "web"), offline},
		"restart, no such service":   {restart(id, "mail"), missing},
		"restart, a bad ID":          {restart("shop", ""), invalid},
		"restart, no such app":       {restart(uuid.NewString(), ""), missing},
		"log, offline":               {read(id, "web", 0), offline},
		"log, no service":            {read(id, "", 0), invalid},
		"log, no such service":       {read(id, "../web", 0), missing},
		"log, too many lines":        {read(id, "web", 1001), invalid},
		"sizes, offline":             {sizes(id), offline},
		"update, offline":            {update(id), offline},
		"update, no such app":        {update(uuid.NewString()), missing},
		"sizes, no such app":         {sizes(uuid.NewString()), missing},
		"stop, no such app":          {stop(uuid.NewString()), missing},
		"stop, a bad ID":             {stop("shop"), invalid},
	} {
		if code(tc.err) != tc.code {
			t.Errorf("%s: %v, want %v", name, tc.err, tc.code)
		}
	}
	if n := h.auditCount(audit.ActionContainerAppRestarted) + h.auditCount(audit.ActionContainerImages); n != 0 {
		t.Errorf("%d restarts and updates recorded that did not happen", n)
	}
	if _, err := apps.RemoveContainerApp(h.owner, &hostingv1.RemoveContainerAppRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if err := read(id, "web", 0); code(err) != missing {
		t.Errorf("the log of a removed app: %v", err)
	}
}
