// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"maps"
	"slices"
	"strings"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
)

// rule says what Innkeeper does with a key. A key without a rule is
// refused, so a new version of the format brings nothing in unseen.
type rule struct {
	kind hostingv1.ComposeFindingKind
	msg  string
}

// used is the rule of a key that translate reads. It says itself what in it
// is refused.
var used = rule{}

func without(msg string) rule { return rule{noEffect, msg} }

func refuse(msg string) rule { return rule{refused, msg} }

const (
	namespaces = "a container cannot share the server's namespaces, or another container's"
	hooks      = "Innkeeper runs no commands around a service's start and stop: use a service of its own, with depends_on"
	cpu        = "the project's CPU limit applies to all its containers together"
	devices    = "containers cannot use the server's devices"
	ownFile    = "Innkeeper opens no file that the Compose file names"
)

// topKeys are the rules of the file's top level.
var topKeys = map[string]rule{
	"services": used,
	"volumes":  used,
	"configs":  used,
	"networks": used,
	"name":     without("the app's name in Innkeeper is used"),
	"include":  refuse(ownFile + ": put everything in this one"),
	"secrets":  refuse("use a secret variable of the app in the service's environment instead"),
	"models":   refuse("Innkeeper runs no models"),
	"jobs":     refuse("Innkeeper runs services only: use a scheduled job of the project"),
}

// serviceKeys are the rules of a service's keys.
var serviceKeys = map[string]rule{
	"image":             used,
	"command":           used,
	"entrypoint":        used,
	"environment":       used,
	"ports":             used,
	"expose":            used,
	"volumes":           used,
	"tmpfs":             used,
	"configs":           used,
	"depends_on":        used,
	"links":             used,
	"healthcheck":       used,
	"restart":           used,
	"user":              used,
	"working_dir":       used,
	"hostname":          used,
	"init":              used,
	"read_only":         used,
	"shm_size":          used,
	"stop_signal":       used,
	"stop_grace_period": used,
	"cap_drop":          used,
	"mem_limit":         used,
	"pids_limit":        used,
	"deploy":            used,
	"networks":          used,
	"profiles":          used,
	"scale":             used,
	"network_mode":      used,
	"pid":               used,
	"ipc":               used,
	"uts":               used,
	"cgroup":            used,
	"userns_mode":       used,

	"container_name":     without("Innkeeper names the containers"),
	"labels":             without("nothing on the server reads containers' labels"),
	"label_file":         without("nothing on the server reads containers' labels"),
	"annotations":        without("nothing on the server reads containers' annotations"),
	"logging":            without("the server's journal keeps the output, and the panel shows it"),
	"platform":           without("the image for the server's own processor is used"),
	"cpus":               without(cpu),
	"cpu_count":          without(cpu),
	"cpu_percent":        without(cpu),
	"cpu_period":         without(cpu),
	"cpu_quota":          without(cpu),
	"cpu_rt_period":      without(cpu),
	"cpu_rt_runtime":     without(cpu),
	"cpu_shares":         without(cpu),
	"cpuset":             without(cpu),
	"mem_reservation":    without("memory is limited, not reserved"),
	"mem_swappiness":     without("the server's own setting applies"),
	"memswap_limit":      without("the memory limit applies"),
	"oom_kill_disable":   without("a container that reaches its memory limit is ended"),
	"oom_score_adj":      without("a container that reaches its memory limit is ended"),
	"blkio_config":       without("the project's own limits apply"),
	"ulimits":            without("the project's own limits apply"),
	"attach":             without("the panel shows every service's output"),
	"stdin_open":         without("nobody types to a service"),
	"tty":                without("nobody types to a service"),
	"pull_policy":        without("an image stays the same until you update it"),
	"pull_refresh_after": without("an image stays the same until you update it"),
	"develop":            without("it is for a developer's own computer"),
	"dns":                without("the server's name servers are used"),
	"dns_opt":            without("the server's name servers are used"),
	"dns_search":         without("the server's name servers are used"),
	"domainname":         without("services find each other by their names"),
	"mac_address":        without("Innkeeper chooses the containers' addresses"),

	"build":               refuse("Innkeeper runs images and builds none: remove it, and give an image built elsewhere"),
	"env_file":            refuse(ownFile + ": put the variables in environment, with the app's variables for their values"),
	"extends":             refuse(ownFile + ", and repeats no service: write the service out"),
	"secrets":             refuse("use a secret variable of the app in environment instead"),
	"privileged":          refuse("a container never gets the server's own rights"),
	"cap_add":             refuse("containers have Podman's usual capabilities, and get no others"),
	"security_opt":        refuse("Innkeeper sets the containers' security itself"),
	"sysctls":             refuse("kernel settings cannot be changed"),
	"devices":             refuse(devices),
	"device_cgroup_rules": refuse(devices),
	"gpus":                refuse(devices),
	"cgroup_parent":       refuse("containers stay within the project's limits"),
	"use_api_socket":      refuse("containers get no access to what runs them"),
	"volumes_from":        refuse("give both services the same named volume"),
	"external_links":      refuse("a container reaches the services of its own app only"),
	"extra_hosts":         refuse("other hosts' names cannot be added, and a container cannot reach what listens on the server's loopback only"),
	"group_add":           refuse("not offered: use user, with a group after a colon"),
	"umask":               refuse("not offered"),
	"runtime":             refuse("not offered"),
	"isolation":           refuse("not offered"),
	"credential_spec":     refuse("it is for Windows"),
	"storage_opt":         refuse("not offered"),
	"provider":            refuse("not offered"),
	"models":              refuse("Innkeeper runs no models"),
	"pre_start":           refuse(hooks),
	"post_start":          refuse(hooks),
	"pre_stop":            refuse(hooks),
}

// deployKeys are the rules of a service's deploy section.
var deployKeys = map[string]rule{
	"replicas":        used,
	"mode":            used,
	"resources":       used,
	"restart_policy":  used,
	"labels":          without("nothing on the server reads containers' labels"),
	"placement":       without("the app runs on the project's server"),
	"update_config":   without("a changed service is replaced at once"),
	"rollback_config": without("a changed service is replaced at once"),
	"endpoint_mode":   without("each service is one container"),
}

// volumeKeys, networkKeys and configKeys are the rules of a named volume,
// a network and a config.
var (
	volumeKeys = map[string]rule{
		"driver":      used,
		"driver_opts": refuse("a volume is a folder that Innkeeper makes, and takes no options"),
		"external":    refuse("an app has volumes of its own only"),
		"labels":      without("nothing on the server reads volumes' labels"),
		"name":        without("Innkeeper names the volumes, and keeps each app's apart"),
	}
	networkKeys = map[string]rule{
		"external": refuse("an app cannot join a network from outside it"),
	}
	configKeys = map[string]rule{
		"content":         used,
		"name":            without("the config is found by its key"),
		"labels":          without("nothing on the server reads configs' labels"),
		"file":            refuse(ownFile + ": give the config's text in content, or mount the file from the app's folder"),
		"environment":     refuse("give the config's text in content"),
		"external":        refuse("an app has configs of its own only"),
		"template_driver": refuse("not offered"),
	}
)

// apply looks at each key of a part of the file and says what its rule
// says. A value that asks for nothing, such as "privileged: false", is
// fine.
func (r *reader) apply(service, prefix string, part map[string]any, rules map[string]rule) {
	for _, k := range slices.Sorted(maps.Keys(part)) {
		if strings.HasPrefix(k, "x-") || asksNothing(part[k]) {
			continue
		}
		rule, ok := rules[k]
		if !ok {
			rule = refuse("this version of Innkeeper does not know it")
		}
		if rule != used {
			r.find(rule.kind, service, prefix+k, rule.msg)
		}
	}
}

func asksNothing(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// checkTop checks the file's top level, and its volumes, networks and
// configs.
func (r *reader) checkTop(dict map[string]any) {
	r.apply("", "", dict, topKeys)
	for section, rules := range map[string]map[string]rule{"volumes": volumeKeys, "configs": configKeys} {
		parts, _ := dict[section].(map[string]any)
		for name, v := range parts {
			if part, ok := v.(map[string]any); ok {
				r.apply("", section+"."+name+".", part, rules)
				if d, _ := part["driver"].(string); d != "" && d != "local" {
					r.refuse("", section+"."+name+".driver", "a volume is a folder that Innkeeper makes")
				}
			}
		}
	}
	networks, _ := dict["networks"].(map[string]any)
	for name, v := range networks {
		part, _ := v.(map[string]any)
		if !asksNothing(part["external"]) {
			r.apply("", "networks."+name+".", map[string]any{"external": true}, networkKeys)
		}
		if part["internal"] == true {
			r.ignore("", "networks."+name+".internal", "its services can reach the internet like the others")
		}
	}
	if len(networks) > 0 {
		r.ignore("", "networks", "an app has one network, on which all its services meet")
	}
}

// checkServices checks the keys of the services that run.
func (r *reader) checkServices(dict map[string]any) {
	services, _ := dict["services"].(map[string]any)
	for name, v := range services {
		part, _ := v.(map[string]any)
		if leftOut(v) {
			continue
		}
		r.apply(name, "", part, serviceKeys)
		if deploy, ok := part["deploy"].(map[string]any); ok {
			r.apply(name, "deploy.", deploy, deployKeys)
		}
	}
}

// leftOut reports whether a service has profiles: it does not run.
func leftOut(service any) bool {
	part, _ := service.(map[string]any)
	return !asksNothing(part["profiles"])
}
