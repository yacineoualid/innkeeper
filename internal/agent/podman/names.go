// SPDX-License-Identifier: AGPL-3.0-only

// Package podman runs projects' container apps with rootless Podman
// (ADR-0026). Podman runs as the project's user, but in a world that the
// project's own programs cannot reach: its storage is in a folder of its
// own, its configuration is root's, and systemd starts it, in units that
// this package writes. Each service of an app is a unit; one more unit per
// project holds the network that its containers share.
package podman

import (
	"fmt"
	"path/filepath"
	"strconv"
)

const (
	// Program is Podman, on both families of systems.
	Program = "/usr/bin/podman"
	// ConfigDir holds Podman's configuration: root's, and readable.
	ConfigDir = "/etc/innkeeper/containers"
	// AppsDir holds what each service starts with, secrets included. Only
	// root reads it.
	AppsDir = "/etc/innkeeper/container-apps"
	// StoreDir holds each project's images, containers and volumes.
	StoreDir = "/home/.innkeeper/containers"
	// RunDir holds each project's Podman state, gone at a restart of the
	// server, and MountsDir what root mounts and writes for a service as it
	// starts.
	RunDir    = "/run/innkeeper/containers"
	MountsDir = "/run/innkeeper/mounts"
	// pauseDir is the file system of the container that holds a project's
	// network: one small program that waits.
	pauseDir = "/opt/innkeeper/pause"

	unitDir     = "/etc/systemd/system"
	wantsDir    = unitDir + "/multi-user.target.wants"
	tmpfilesDir = "/etc/tmpfiles.d"
	// agentProgram is this agent, which units call to prepare a service.
	agentProgram   = "/usr/bin/innkeeperd"
	nsenterProgram = "/usr/bin/nsenter"

	// Names that people cannot take: an app's name starts with a letter.
	// Every name of a container or a network has a dot, as Podman also takes
	// the start of an ID for a name, and "db" could be one.
	holderName    = "0.holder"
	holderNetwork = "0.net"
)

// Account is a project's account, as Podman needs it.
type Account struct {
	Name string
	// UID is the account's user and group.
	UID uint32
	// IDBase and IDCount are its range of subordinate IDs.
	IDBase, IDCount uint32
}

// store and run are the folders of the account's Podman.
func (a Account) store() string { return filepath.Join(StoreDir, a.Name) }
func (a Account) run() string   { return filepath.Join(RunDir, a.Name) }

// config is a file of the account's in ConfigDir.
func (a Account) config(name string) string {
	return filepath.Join(ConfigDir, "accounts", a.Name, name)
}

func (a Account) slice() string { return "user-" + strconv.FormatUint(uint64(a.UID), 10) + ".slice" }

// HolderUnit is the unit that holds the account's shared network. Accounts'
// names have no hyphen, so no service's unit has its name.
func (a Account) HolderUnit() string { return "innkeeper-ctr-" + a.Name + ".service" }

// ServiceUnit is the unit of a service. An app's name has no dot, so the
// first one ends it: two services never share a unit.
func ServiceUnit(account, app, service string) string {
	return fmt.Sprintf("innkeeper-ctr-%s-%s.%s.service", account, app, service)
}

// ContainerName is the name of a service's container.
func ContainerName(app, service string) string { return app + "." + service }

// NetworkName is the name of an app's network, and VolumeName that of one
// of its volumes: an app's name has no underscore.
func NetworkName(app string) string { return app + ".net" }

// VolumeName is the name of an app's volume.
func VolumeName(app, volume string) string { return app + "_" + volume }

// subnet is the network numbered n, from 0 to 250. It is in the account's
// own network namespace, so two accounts' never meet; but Podman refuses one
// that the server itself has, and what is in it cannot be reached from the
// containers. So it is none of those that Podman (10.88 and 10.89), Docker
// (172.17 and up) or home and office networks take first.
func subnet(n uint32) string { return fmt.Sprintf("10.223.%d.0/24", n) }

// address is a service's address in its app's network.
func address(network, host uint32) string { return fmt.Sprintf("10.223.%d.%d", network, host) }

// The addresses that services get.
const (
	firstHost = 10
	lastHost  = 250
)

func appDir(account, app string) string { return filepath.Join(AppsDir, account, app) }

func mountsOf(account, app, service string) string {
	return filepath.Join(MountsDir, account, app, service)
}
