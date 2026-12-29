// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

func sealed(name string) *agentv1.SealedValue {
	return &agentv1.SealedValue{Sealed: []byte("sealed " + name), Aad: []byte("aad " + name)}
}

func read(file string, settings map[string]string, secrets ...string) *Reading {
	in := Input{File: file, Settings: settings, Secrets: map[string]*agentv1.SealedValue{}}
	for _, s := range secrets {
		in.Secrets[s] = sealed(s)
	}
	return Read(context.Background(), in)
}

// said writes the findings of a kind, one per line.
func said(r *Reading, kind hostingv1.ComposeFindingKind) string {
	var out []string
	for _, f := range r.Findings {
		if f.GetKind() == kind {
			out = append(out, Describe(f))
		}
	}
	return strings.Join(out, "\n")
}

// blog is what a published file looks like.
const blog = `
name: blog
x-env: &env
  TZ: Europe/Paris
  DB_PASSWORD: ${DB_PASSWORD}
services:
  web:
    image: ghcr.io/example/blog:2
    container_name: blog
    restart: unless-stopped
    ports:
      - "8080:80"
    environment:
      <<: *env
      DATABASE_URL: postgres://blog:${DB_PASSWORD}@db:5432/blog?key=${API_KEY}
      SITE_URL: https://${DOMAIN:-example.com}/
      DEBUG: false
      WORKERS: 2
    volumes:
      - ./config:/etc/blog:ro
      - ./uploads/:/srv/uploads
    depends_on:
      db:
        condition: service_healthy
      migrate:
        condition: service_completed_successfully
    healthcheck:
      test: curl -f http://localhost/ || exit 1
      interval: 1m30s
      timeout: 10s
      retries: 5
      start_period: 40s
    deploy:
      resources:
        limits:
          cpus: "0.50"
          memory: 256M
          pids: 200
  migrate:
    image: ghcr.io/example/blog:2
    command: ["./migrate", "--all"]
    restart: "no"
    environment: *env
  db:
    image: postgres:16-alpine
    user: "70:70"
    read_only: true
    init: true
    shm_size: 128mb
    stop_signal: SIGINT
    stop_grace_period: 1m
    cap_drop: [cap_net_raw, ALL]
    tmpfs: /run/postgresql:size=16m,mode=1777
    expose: ["5432"]
    environment:
      - POSTGRES_USER=blog
      - POSTGRES_PASSWORD=${DB_PASSWORD}
      - PGDATA
    volumes:
      - data:/var/lib/postgresql/data
      - type: tmpfs
        target: /tmp
        tmpfs: {size: 10485760}
    configs:
      - source: tuning
        target: /etc/tuning.conf
        mode: 0440
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U $${POSTGRES_USER}"]
    networks:
      back: {aliases: [database]}
configs:
  tuning:
    content: |
      shared_buffers = ${BUFFERS:-64MB}
volumes:
  data:
networks:
  back:
`

func TestRead(t *testing.T) {
	r := read(blog, map[string]string{"PGDATA": "/var/lib/postgresql/data/main", "DOMAIN": "blog.example.org"}, "DB_PASSWORD", "API_KEY")
	if s := said(r, refused); s != "" {
		t.Fatalf("refused: %s", s)
	}
	text := func(s string) *agentv1.SealedValue { return &agentv1.SealedValue{Value: s} }
	variable := func(name string, parts ...*agentv1.SealedValue) *agentv1.ContainerVariable {
		return &agentv1.ContainerVariable{Name: name, Parts: parts}
	}
	want := []*agentv1.ContainerServiceSpec{
		{
			Name: "db", Aliases: []string{"database"}, Image: "docker.io/library/postgres:16-alpine",
			Environment: []*agentv1.ContainerVariable{
				variable("PGDATA", text("/var/lib/postgresql/data/main")),
				variable("POSTGRES_PASSWORD", sealed("DB_PASSWORD")),
				variable("POSTGRES_USER", text("blog")),
			},
			Ports: []*agentv1.ContainerPort{{ContainerPort: 5432}},
			Mounts: []*agentv1.ContainerMount{
				{Kind: "tmpfs", Target: "/run/postgresql", SizeBytes: 16 << 20},
				{Kind: "tmpfs", Target: "/tmp", SizeBytes: 10 << 20},
				{Kind: "volume", Source: "data", Target: "/var/lib/postgresql/data"},
			},
			Files: []*agentv1.ContainerFile{{Target: "/etc/tuning.conf", Content: "shared_buffers = 64MB\n", Mode: 0o440}},
			HealthCheck: &agentv1.ContainerHealthCheck{
				Test: []string{"CMD-SHELL", "pg_isready -U ${POSTGRES_USER}"}, IntervalSeconds: 30, TimeoutSeconds: 30, Retries: 3,
			},
			Restart: "on-failure", User: "70:70", Init: true, ReadOnly: true, ShmSizeBytes: 128 << 20,
			StopSignal: "SIGINT", StopGraceSeconds: 60, CapDrop: []string{"NET_RAW", "ALL"},
		},
		{
			Name: "migrate", Image: "ghcr.io/example/blog:2", Command: &agentv1.StringList{Values: []string{"./migrate", "--all"}},
			Environment: []*agentv1.ContainerVariable{variable("DB_PASSWORD", sealed("DB_PASSWORD")), variable("TZ", text("Europe/Paris"))},
			Restart:     "no",
		},
		{
			Name: "web", Image: "ghcr.io/example/blog:2",
			Environment: []*agentv1.ContainerVariable{
				variable("DATABASE_URL", text("postgres://blog:"), sealed("DB_PASSWORD"), text("@db:5432/blog?key="), sealed("API_KEY")),
				variable("DB_PASSWORD", sealed("DB_PASSWORD")),
				variable("DEBUG", text("false")),
				variable("SITE_URL", text("https://blog.example.org/")),
				variable("TZ", text("Europe/Paris")),
				variable("WORKERS", text("2")),
			},
			Ports: []*agentv1.ContainerPort{{ContainerPort: 80}},
			Mounts: []*agentv1.ContainerMount{
				{Kind: "folder", Source: "config", Target: "/etc/blog", ReadOnly: true},
				{Kind: "folder", Source: "uploads", Target: "/srv/uploads"},
			},
			DependsOn: []*agentv1.ContainerDependency{{Service: "db", Condition: "healthy"}, {Service: "migrate", Condition: "completed"}},
			HealthCheck: &agentv1.ContainerHealthCheck{
				Test:            []string{"CMD-SHELL", "curl -f http://localhost/ || exit 1"},
				IntervalSeconds: 90, TimeoutSeconds: 10, Retries: 5, StartPeriodSeconds: 40,
			},
			Restart: "always", MemoryMaxBytes: 256 << 20, TasksMax: 200,
		},
	}
	if len(r.Services) != len(want) {
		t.Fatalf("%d services", len(r.Services))
	}
	for i, s := range r.Services {
		if !proto.Equal(s, want[i]) {
			t.Errorf("service %s:\n got %v\nwant %v", s.GetName(), s, want[i])
		}
	}
	if !slices.Equal(r.Volumes, []string{"data"}) {
		t.Errorf("volumes %v", r.Volumes)
	}
	none := said(r, noEffect)
	for _, s := range []string{
		"name: ", "networks: an app has one network", "web, container_name: ", "web, ports: the server's own ports",
		"web, deploy.resources.limits.cpus: ",
	} {
		if !strings.Contains(none, s) {
			t.Errorf("no finding %q in:\n%s", s, none)
		}
	}
	if n := strings.Count(none, "\n") + 1; n != 5 {
		t.Errorf("%d findings:\n%s", n, none)
	}
	var vars []string
	for _, v := range r.Variables {
		vars = append(vars, fmt.Sprintf("%s=%s set:%v secret:%v", v.GetName(), v.GetDefaultValue(), v.GetSet(), v.GetSecret()))
	}
	if got, want := strings.Join(vars, "\n"), strings.Join([]string{
		"API_KEY= set:true secret:true",
		"BUFFERS=64MB set:false secret:false",
		"DB_PASSWORD= set:true secret:true",
		"DOMAIN=example.com set:true secret:false",
		"PGDATA= set:true secret:false",
	}, "\n"); got != want {
		t.Errorf("variables:\n%s", got)
	}
}

// one is a file with one service that has a key, besides its image.
func one(key string) string {
	return "services:\n  a:\n    image: x\n    " + strings.ReplaceAll(key, "\n", "\n    ") + "\n"
}

func TestRefused(t *testing.T) {
	long := strings.Repeat("a", 64)
	for file, want := range map[string]string{
		"":                                     "the file is empty",
		"a: b: c":                              "mapping values are not allowed",
		"- a":                                  "must be a mapping",
		"services: {}":                         "no services",
		"services:\n  a: {}":                   "a, image: give an image",
		"\xff\xfe":                             "UTF-8",
		one("nope: 1"):                         "a, nope: Compose has no such key",
		one("image: y"):                        "already defined",
		one("privileged: true"):                "a, privileged: a container never gets the server's own rights",
		one("cap_add: [SYS_ADMIN]"):            "a, cap_add",
		one("devices: [/dev/kvm]"):             "a, devices",
		one("device_cgroup_rules: [c 1:3 mr]"): "a, device_cgroup_rules",
		one("gpus: all"):                       "a, gpus",
		one("security_opt: [seccomp:unconfined]"):                 "a, security_opt",
		one("sysctls: {net.core.somaxconn: 1024}"):                "a, sysctls",
		one("cgroup_parent: x"):                                   "a, cgroup_parent",
		one("cgroup: host"):                                       "a, cgroup",
		one("network_mode: host"):                                 "a, network_mode: a container cannot use the server's own network",
		one("network_mode: service:b"):                            "a, network_mode",
		one("network_mode: none"):                                 "a, network_mode",
		one("pid: host"):                                          "a, pid",
		one("ipc: host"):                                          "a, ipc",
		one("uts: host"):                                          "a, uts",
		one("userns_mode: host"):                                  "a, userns_mode",
		one("runtime: runc"):                                      "a, runtime",
		one("use_api_socket: true"):                               "a, use_api_socket",
		one("volumes_from: [b]"):                                  "a, volumes_from",
		one("extra_hosts: ['host.docker.internal:host-gateway']"): "a, extra_hosts",
		one("env_file: .env"):                                     "a, env_file: no file that the Compose file names",
		one("extends: {file: /etc/passwd, service: b}"):           "a, extends: no file that the Compose file names",
		one("post_start: [{command: x}]"):                         "a, post_start",
		one("build: ."):                                           "a, build: images run here",
		"services:\n  a:\n    build: .":                           "a, build: images run here",
		one("secrets: [s]") + "secrets: {s: {file: /etc/shadow}}": "secrets: use a secret variable",
		one("scale: 3"):                                           "a, scale: each service is one container",
		one("deploy: {replicas: 2}"):                              "a, deploy.replicas",
		one("deploy: {resources: {reservations: {devices: [{capabilities: [gpu]}]}}}"):                     "a, deploy.resources.reservations: containers cannot use",
		"include: [/etc/passwd]\n" + one("init: true"):                                                     "include: no file that the Compose file names",
		one("volumes: ['/etc:/host']"):                                                                     "a, volumes: /etc is outside the app's folder",
		one("volumes: ['/var/run/docker.sock:/var/run/docker.sock:ro']"):                                   "who holds docker.sock can run anything",
		one("volumes: ['../other:/x']"):                                                                    "outside the app's folder",
		one("volumes: ['./a/../../other:/x']"):                                                             "outside the app's folder",
		one("volumes: ['~/.ssh:/x']"):                                                                      "outside the app's folder",
		one("volumes: [{type: bind, source: '', target: /x}]"):                                             "a, volumes",
		one("volumes: [{type: bind, source: './a:b', target: /x}]"):                                        "is not a path that can be mounted",
		one("volumes: [{type: bind, source: ./a, target: '/x:ro,exec'}]"):                                  "is not an absolute path in the container",
		one("volumes: [{type: bind, source: ./a, target: x}]"):                                             "is not an absolute path in the container",
		one("volumes: ['./a:/']"):                                                                          "a, volumes",
		one("volumes: ['./a:/x']\ntmpfs: /x/"):                                                             "two things are mounted at /x",
		one("volumes: ['./a:/x:rshared']"):                                                                 "propagation",
		one("volumes: [/data]"):                                                                            "give the volume at /data a name",
		one("volumes: ['db:/data']"):                                                                       "the volume db is not under the file's volumes",
		one("volumes: [{type: image, source: y, target: /x}]"):                                             "are not offered",
		one("volumes: ['db:/data']") + "volumes: {db: {external: true}}":                                   "volumes.db.external",
		one("volumes: ['db:/data']") + "volumes: {db: {driver_opts: {type: none, o: bind, device: /etc}}}": "volumes.db.driver_opts",
		one("volumes: ['db:/data']") + "volumes: {db: {driver: nfs}}":                                      "volumes.db.driver",
		one("networks: [n]") + "networks: {n: {external: true}}":                                           "networks.n.external",
		one("configs: [c]") + "configs: {c: {file: /etc/shadow}}":                                          "configs.c.file: no file that the Compose file names",
		one("configs: [c]") + "configs: {c: {environment: HOME}}":                                          "configs.c.environment",
		one("configs: [c]") + "configs: {c: {external: true}}":                                             "configs.c.external",
		one("configs: [c]"):                                         "the config c is not under",
		one("ports: ['53:53/udp']"):                                 "only TCP ports",
		one("ports: ['80:0']"):                                      "a, ports",
		one("ports: ['1-65535:1-65535']"):                           "too many ports",
		one("ports: ['${A:-1}-65535']"):                             "too many ports",
		one("expose: ['1-60000']"):                                  "too many ports",
		one("expose: ['1-41']"):                                     "an app may have 40 ports; its services have 41",
		one("expose: [http]"):                                       "a, expose",
		one("depends_on: [b]"):                                      "there is no service b",
		one("depends_on: [a]"):                                      "in a circle",
		one("depends_on: [b]") + "  b: {image: y, depends_on: [a]}": "in a circle",
		one("depends_on: [b]") + "  b: {image: y, profiles: [dev]}": "b is left out",
		one("depends_on: {b: {condition: service_healthy}}") + "  b: {image: y, healthcheck: {disable: true}}":   "can never be healthy",
		one("depends_on: {b: {condition: service_completed_successfully}}") + "  b: {image: y, restart: always}": "never completes",
		one("links: [b]"): "there is no service b",
		one("links: ['b:c']") + "  b: {image: y}\n  c: {image: z}": "the name c is taken by the service c",
		one("profiles: [dev]"):                                         "none would run",
		one("image: ''"):                                               "already defined",
		"services: {a: {image: 'Not An Image'}}":                       "is not an image's name",
		"services: {A: {image: x}}":                                    "A: a service's name has lowercase",
		"services: {" + long + ": {image: x}}":                         "up to 63",
		one("user: '1000;id'"):                                         "a, user",
		one("user: '70000'"):                                           "a, user",
		one("working_dir: app"):                                        "a, working_dir",
		one("hostname: 'a b'"):                                         "a, hostname",
		one("stop_signal: '9 --privileged'"):                           "a, stop_signal",
		one("stop_grace_period: 1h"):                                   "a time here is at most 5m",
		one("cap_drop: ['--privileged']"):                              "a, cap_drop",
		one("mem_limit: 1m"):                                           "at least 16 MiB",
		one("mem_limit: lots"):                                         "a, mem_limit",
		one("restart: sometimes"):                                      "a, restart",
		one("environment: {'A B': x}"):                                 "is not a variable's name",
		one("environment: {A: \"x\\0y\"}"):                             "NUL",
		one("healthcheck: {test: [sh, -c, x]}"):                        "a, healthcheck",
		one("healthcheck: {test: [CMD]}"):                              "a, healthcheck",
		one("healthcheck: {test: x, interval: 100h}"):                  "at most 24h",
		one("command: ${"):                                             "a $ here starts no variable",
		one("command: ${A:?choose one}"):                               "the file needs a value for the variable A: choose one",
		one("command: ${EMPTY:?}"):                                     "the file needs a value for the variable EMPTY",
		one("command: ${SECRET}"):                                      "a, command: the secret SECRET can only be used in a service's environment",
		one("command: x --key ${A:-${SECRET}}"):                        "$$SECRET reads it from the environment",
		one("healthcheck: {test: 'curl ${SECRET}'}"):                   "a, healthcheck: the secret SECRET",
		one("image: ${SECRET}"):                                        "already defined",
		one("mem_limit: ${SECRET}"):                                    "mem_limit",
		one("init: ${SECRET}"):                                         "init",
		one("labels: ['x=${SECRET}']"):                                 "a, labels: the secret SECRET",
		one("environment: ['${SECRET}=x']"):                            "a, environment: the secret SECRET",
		one("volumes: ['./${SECRET}:/x']"):                             "the secret SECRET",
		one("configs: [c]") + "configs: {c: {content: 'x ${SECRET}'}}": "the secret SECRET",
	} {
		r := read(file, map[string]string{"EMPTY": ""}, "SECRET")
		got := said(r, refused)
		if !strings.Contains(got, want) {
			t.Errorf("%q\n   says %q\n   want %q", file, got, want)
		}
		if strings.Contains(got+said(r, noEffect), "innkeeper-secret-") {
			t.Errorf("%q: a secret's mark is shown: %s", file, got)
		}
	}
}

func TestNoEffect(t *testing.T) {
	for key, want := range map[string]string{
		"labels: [traefik.enable=true]":                     "a, labels: ",
		"logging: {driver: json-file}":                      "a, logging: ",
		"platform: linux/arm64":                             "a, platform: ",
		"cpus: 2":                                           "a, cpus: ",
		"ulimits: {nofile: 65536}":                          "a, ulimits: ",
		"label_file: /etc/passwd":                           "a, label_file: ",
		"pull_policy: always":                               "a, pull_policy: ",
		"dns: 1.1.1.1":                                      "a, dns: ",
		"tty: true":                                         "a, tty: ",
		"environment: [HOME]":                               "a, environment: the app has no variable HOME",
		"restart: on-failure:3":                             "a, restart: ",
		"deploy: {update_config: {parallelism: 1}}":         "a, deploy.update_config: ",
		"deploy: {resources: {reservations: {memory: 1G}}}": "a, deploy.resources.reservations: ",
		"volumes: ['./a:/x:z']":                             "a, volumes: ",
		"privileged: false":                                 "",
		"cap_add: []":                                       "",
		"ipc: private":                                      "",
		"network_mode: bridge":                              "",
		"ports: [80]":                                       "",
		"x-anything: {privileged: true}":                    "",
		"environment: {A: '${NOT_THERE}'}":                  "",
	} {
		r := read(one(key), nil)
		if s := said(r, refused); s != "" {
			t.Errorf("%q is refused: %s", key, s)
		}
		if got := said(r, noEffect); (want == "") != (got == "") || !strings.HasPrefix(got, want) {
			t.Errorf("%q says %q, want %q", key, got, want)
		}
	}
}

// TestEveryKeyHasARule reads the format's own schema: a key that a new
// version adds needs a decision here.
func TestEveryKeyHasARule(t *testing.T) {
	top, service := schemaKeys(t)
	if len(top) < 5 || len(service) < 70 {
		t.Fatalf("%d and %d keys in the schema", len(top), len(service))
	}
	for _, k := range top {
		if _, ok := topKeys[k]; !ok && k != "version" {
			t.Errorf("no rule for %s", k)
		}
	}
	for _, k := range service {
		if _, ok := serviceKeys[k]; !ok {
			t.Errorf("no rule for a service's %s", k)
		}
	}
}

func TestServiceValues(t *testing.T) {
	get := func(key string) *agentv1.ContainerServiceSpec {
		t.Helper()
		r := read(one(key), nil)
		if len(r.Services) != 1 || len(r.Refused()) > 0 {
			t.Fatalf("%s: %v", key, r.Findings)
		}
		return r.Services[0]
	}
	if s := get("init: false"); s.GetCommand() != nil || s.GetEntrypoint() != nil || s.GetHealthCheck() != nil || s.GetImage() != "docker.io/library/x:latest" {
		t.Errorf("a bare service: %v", s)
	}
	for _, key := range []string{"entrypoint: []\ncommand: []", "entrypoint: ''\ncommand: ''"} {
		if s := get(key); s.GetCommand() == nil || s.GetEntrypoint() == nil || len(s.GetCommand().GetValues())+len(s.GetEntrypoint().GetValues()) != 0 {
			t.Errorf("%q does not clear the image's own: %v", key, s)
		}
	}
	if s := get("command: sh -c 'echo $$HOME \"a b\"'"); !slices.Equal(s.GetCommand().GetValues(), []string{"sh", "-c", `echo $HOME "a b"`}) {
		t.Errorf("command %q", s.GetCommand().GetValues())
	}
	for key, want := range map[string]string{
		"init: true":              "on-failure",
		"restart: always":         "always",
		"restart: unless-stopped": "always",
		"restart: 'no'":           "no",
		"restart: no":             "no",
		"restart: on-failure":     "on-failure",
		"deploy: {restart_policy: {condition: any}}":                   "always",
		"deploy: {restart_policy: {condition: none}}\nrestart: always": "no",
		"deploy: {restart_policy: {condition: on-failure}}":            "on-failure",
	} {
		if s := get(key); s.GetRestart() != want {
			t.Errorf("%q: restart %q, want %q", key, s.GetRestart(), want)
		}
	}
	if s := get("healthcheck: {disable: true}"); !s.GetHealthCheck().GetDisabled() {
		t.Errorf("health check %v", s.GetHealthCheck())
	}
	if s := get("healthcheck: {test: [NONE]}"); !s.GetHealthCheck().GetDisabled() {
		t.Errorf("health check %v", s.GetHealthCheck())
	}
	if s := get("healthcheck: {interval: 500ms}"); s.GetHealthCheck().GetIntervalSeconds() != 1 || len(s.GetHealthCheck().GetTest()) != 0 {
		t.Errorf("health check %v", s.GetHealthCheck())
	}
	if s := get("volumes: ['.:/app']"); s.GetMounts()[0].GetSource() != "" || s.GetMounts()[0].GetKind() != "folder" {
		t.Errorf("the app's folder: %v", s.GetMounts())
	}
	digest := "sha256:" + strings.Repeat("ab", 32)
	r := read("services: {a: {image: 'localhost:5000/me/app:1@"+digest+"'}}", nil)
	if got := r.Services[0].GetImage(); got != "localhost:5000/me/app:1@"+digest {
		t.Errorf("image %s, %v", got, r.Findings)
	}
	// A link is a name, and an order.
	r = read(one("links: ['b:database']")+"  b: {image: y}", nil)
	if len(r.Refused()) > 0 || !slices.Equal(r.Services[1].GetAliases(), []string{"database"}) || r.Services[0].GetDependsOn()[0].GetService() != "b" {
		t.Errorf("a link: %v, %v", r.Services, r.Findings)
	}
	// One that is not required may be missing.
	if s := get("depends_on: {b: {condition: service_started, required: false}}"); len(s.GetDependsOn()) != 0 {
		t.Errorf("depends on %v", s.GetDependsOn())
	}
	// A service with a dot in its name keeps its errors.
	r = read("services: {a: {image: x}, a.b: {image: x, nope: 1}}", nil)
	if f := r.Refused(); len(f) != 1 || f[0].GetService() != "a.b" || f[0].GetKey() != "nope" {
		t.Errorf("findings %v", f)
	}
}

// TestSecretsStayOut looks for the marks everywhere in what is read, and
// checks that a refused file carries no secret.
func TestSecretsStayOut(t *testing.T) {
	for _, file := range []string{blog, one("command: ${DB_PASSWORD}\nenvironment: {A: '${DB_PASSWORD}'}")} {
		r := read(file, nil, "DB_PASSWORD", "API_KEY")
		for _, s := range r.Services {
			if strings.Contains(s.String(), "innkeeper-secret-") {
				t.Errorf("a mark is left in %v", s)
			}
			if len(r.Refused()) > 0 && strings.Contains(s.String(), "sealed") {
				t.Errorf("a refused file has a secret: %v", s)
			}
		}
	}
}

// TestReadAtOnce reads files side by side, as people check theirs: the
// library keeps state of its own, which the race detector watches here.
func TestReadAtOnce(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			r := read("version: '3.8'\n"+blog, map[string]string{"DOMAIN": fmt.Sprintf("d%d.example", i)}, "DB_PASSWORD", "API_KEY")
			if len(r.Refused()) > 0 || r.Services[2].GetEnvironment()[3].GetParts()[0].GetValue() != fmt.Sprintf("https://d%d.example/", i) {
				t.Errorf("reader %d: %v, %v", i, r.Findings, r.Services)
			}
		})
	}
	wg.Wait()
}

// TestBounded reads files made to take long.
func TestBounded(t *testing.T) {
	list := func(s string, n int) string { return "[" + strings.TrimSuffix(strings.Repeat(s+",", n), ",") + "]" }
	bomb := "x-a0: &a0 [x,x,x,x,x,x,x,x,x]\n"
	for i := 1; i < 9; i++ {
		bomb += fmt.Sprintf("x-a%d: &a%d %s\n", i, i, list(fmt.Sprintf("*a%d", i-1), 9))
	}
	many := "services:\n"
	for i := range 3000 {
		many += fmt.Sprintf("  s%d:\n    image: x\n    environment: {A: b, C: d}\n", i)
	}
	full := "services:\n"
	for i := range container.MaxServices {
		full += fmt.Sprintf("  s%d:\n    image: x\n    environment:\n", i)
		for j := range 100 {
			full += fmt.Sprintf("      V%d: \"${A:-x} ${B:-y} $C\"\n", j)
		}
	}
	big := map[string]string{"A": strings.Repeat("x", container.MaxValue)}
	for name, tc := range map[string]struct {
		file     string
		settings map[string]string
		ok       bool
	}{
		"a full app":                      {file: full, ok: true},
		"aliases of aliases":              {file: bomb + one("init: true")},
		"an alias of itself":              {file: "x-a: &a [*a]\n" + one("init: true")},
		"a long text, aliased":            {file: "x-a: &a \"" + strings.Repeat("y", 20000) + "\"\n" + one("command: "+list("*a", 5000))},
		"many services":                   {file: many},
		"too many services":               {file: many[:2000]},
		"deep lists":                      {file: "x-a: " + strings.Repeat("[", 9000) + strings.Repeat("]", 9000) + "\n" + one("init: true"), ok: true},
		"many defaults in a line":         {file: one("command: \"" + strings.Repeat("${a:-}", 30000) + "\"")},
		"many aliased defaults":           {file: "x-a: &a \"" + strings.Repeat("${a:-}", 300) + "\"\n" + one("command: "+list("*a", 5000))},
		"nested defaults":                 {file: one("command: \"" + strings.Repeat("${a:-", 20000) + strings.Repeat("}", 20000) + "\"")},
		"a long value, many times":        {file: one("command: \"" + strings.Repeat("$A ", 80000) + "\""), settings: big},
		"a long value, in ports":          {file: one("ports: " + list("\""+strings.Repeat("$A", 500)+"\"", 200)), settings: big},
		"all the ports":                   {file: one("ports: " + list("\"1-65535:1-65535\"", 2000))},
		"all the ports, through an alias": {file: "x-p: &p \"1-65535\"\nx-l: &l " + list("*p", 3000) + "\n" + one("ports: *l")},
		"too long":                        {file: one("command: " + strings.Repeat("x", container.MaxFile))},
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			r := read(tc.file, tc.settings)
			took := time.Since(start)
			if ok := len(r.Refused()) == 0; ok != tc.ok {
				t.Errorf("read %v: %.300s", ok, said(r, refused))
			}
			t.Logf("%v: %.120s", took.Round(time.Millisecond), said(r, refused))
			// A generous limit, for slow machines: without the limits these
			// take minutes.
			if took > 10*time.Second {
				t.Errorf("took %v", took)
			}
		})
	}
}

func FuzzRead(f *testing.F) {
	f.Add(blog, "x")
	f.Add(one("command: ${A:-${SECRET}} $$A ${B?x}"), "")
	f.Add("a: &a [*a]", "")
	f.Add("services: {a: {image: x, ports: ['${A}-90']}}", "80")
	f.Fuzz(func(t *testing.T, file, value string) {
		// The fuzzer itself does not mind an input that never ends.
		slow := time.AfterFunc(10*time.Second, func() { panic(fmt.Sprintf("reading takes too long: %q, A=%q", file, value)) })
		defer slow.Stop()
		r := read(file, map[string]string{"A": value}, "SECRET", "DB_PASSWORD")
		if len(r.Refused()) == 0 && len(r.Services) == 0 {
			t.Error("a file without services is accepted")
		}
		for _, s := range r.Services {
			if strings.Contains(s.String(), "innkeeper-secret-") {
				t.Error("a mark is left")
			}
			for _, m := range s.GetMounts() {
				if m.GetKind() == "folder" && (strings.HasPrefix(m.GetSource(), "/") || strings.HasPrefix(m.GetSource(), "..")) {
					t.Errorf("the folder %q is outside the app's", m.GetSource())
				}
			}
		}
	})
}
