// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type EdgeCertificate, NodeRole, NodeStatus } from "@innkeeper/api";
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
  [NodeStatus.ONLINE]: { label: "There", tone: "success" },
  [NodeStatus.OFFLINE]: { label: "Does not answer", tone: "danger" },
  [NodeStatus.WAITING]: { label: "Has not called yet", tone: "warning" },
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

/** Where the installer of a version is. */
const installer = (version: string) =>
  `https://github.com/yacineoualid/innkeeper/releases/download/v${version}/install.sh`;

/** A version that was given out, without its v; undefined for one that somebody built themselves. */
export const given = (version: string) =>
  /^v?(\d+\.\d+\.\d+(?:-(?:alpha|beta|rc)\.\d+)?)$/.exec(version)?.[1];

/** The command for a server that has the agent already. */
export const joinCommand = (token: string) => `sudo innkeeperd join ${token}`;

/** The command that joins a new server: it gets the installer of this version, and runs it. */
export function addCommand(token: string, version: string): string {
  const v = given(version);
  return v
    ? `curl -fsSLO ${installer(v)} && sudo bash install.sh --join ${token}`
    : joinCommand(token);
}

/** How soon a certificate expires, as a tone and a word, or undefined if not soon. */
export function certificateExpiry(
  cert: EdgeCertificate,
  now = new Date(),
): { label: string; tone: Tone } | undefined {
  if (!cert.notAfter) return undefined;
  const days = (timestampDate(cert.notAfter).getTime() - now.getTime()) / 86_400_000;
  if (days < 0) return { label: "Expired", tone: "danger" };
  if (days < 14) return { label: "Expires soon", tone: "warning" };
  return undefined;
}
