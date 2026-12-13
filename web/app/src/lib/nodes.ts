// SPDX-License-Identifier: AGPL-3.0-only

import { type Node, NodeRole, NodeStatus } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

/** Server roles in the order of the plan, with a name and what each does. */
export const nodeRoles: { role: NodeRole; name: string; description: string }[] = [
  {
    role: NodeRole.CONTROL,
    name: "Control plane",
    description: "Runs innkeeper-core and its database.",
  },
  { role: NodeRole.EDGE, name: "Edge", description: "Terminates TLS and routes web traffic." },
  { role: NodeRole.WEB, name: "Web", description: "Runs websites, apps and cron jobs." },
  { role: NodeRole.DATABASE, name: "Database", description: "Runs MariaDB, MySQL and PostgreSQL." },
  { role: NodeRole.MAIL_MX, name: "Mail in", description: "Receives mail and filters spam." },
  {
    role: NodeRole.MAIL_STORE,
    name: "Mailboxes",
    description: "Stores mailboxes and serves IMAP.",
  },
  { role: NodeRole.MAIL_OUT, name: "Mail out", description: "Sends mail." },
  { role: NodeRole.DNS, name: "DNS", description: "Serves hosted DNS zones." },
  { role: NodeRole.BACKUP, name: "Backup", description: "Stores backups." },
  { role: NodeRole.BUILD, name: "Build", description: "Builds apps from source." },
  { role: NodeRole.GATEWAY, name: "Gateway", description: "SSH, SFTP and webmail access." },
];

/**
 * How often the Servers page refreshes: every 15 seconds, or every 5 while
 * a join token is open, so a server that joins shows up quickly.
 */
export function refreshInterval(openTokens: number): number {
  return openTokens > 0 ? 5_000 : 15_000;
}

/** The name of a role. */
export function roleName(role: NodeRole): string {
  return nodeRoles.find((r) => r.role === role)?.name ?? "Unknown role";
}

const statuses: Record<NodeStatus, { label: string; tone: Tone }> = {
  [NodeStatus.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [NodeStatus.ONLINE]: { label: "Online", tone: "success" },
  [NodeStatus.OFFLINE]: { label: "Offline", tone: "danger" },
  [NodeStatus.WAITING]: { label: "Not connected yet", tone: "warning" },
  [NodeStatus.REMOVED]: { label: "Removed", tone: "neutral" },
};

/** A label and a colour tone for a server's status. */
export function describeStatus(status: NodeStatus): { label: string; tone: Tone } {
  return statuses[status] ?? statuses[NodeStatus.UNSPECIFIED];
}

const units = ["B", "KiB", "MiB", "GiB", "TiB"];

/** A size in bytes for people, such as "7.6 GiB". */
export function formatBytes(bytes: bigint): string {
  let value = Number(bytes);
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  const digits = unit === 0 || value >= 100 ? 0 : 1;
  return `${value.toFixed(digits)} ${units[unit]}`;
}

/** One line about a server's system, such as "Debian 13 · 6.12 · amd64 · 4 CPUs · 7.6 GiB". */
export function describeSystem(node: Node): string {
  const f = node.facts;
  if (!f) return "";
  const parts = [
    f.osName || [f.osId, f.osVersion].filter(Boolean).join(" "),
    f.kernel && `Linux ${f.kernel}`,
    f.arch,
    f.cpus > 0 && `${f.cpus} ${f.cpus === 1 ? "CPU" : "CPUs"}`,
    f.memoryBytes > 0n && formatBytes(f.memoryBytes),
  ];
  return parts.filter(Boolean).join(" · ");
}

/** The command that joins a server with token. */
export function joinCommand(token: string): string {
  return `sudo innkeeperd join ${token}`;
}
