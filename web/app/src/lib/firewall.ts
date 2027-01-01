// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  type FirewallRule,
  type FirewallSettings,
  FirewallSettingsSchema,
  type OwnPort,
  OwnPortSchema,
  Protocol,
  RulePurpose,
} from "@innkeeper/api";

/** A port or a range with its protocol, such as "6000–6010, UDP". */
export function portLabel(p: { port: number; lastPort?: number; protocol: Protocol }): string {
  const range = p.lastPort && p.lastPort !== p.port ? `${p.port}–${p.lastPort}` : `${p.port}`;
  return `${range}, ${p.protocol === Protocol.UDP ? "UDP" : "TCP"}`;
}

/** What a port is for, and what that means. */
const purposes: Record<RulePurpose, [name: string, more: string]> = {
  [RulePurpose.UNSPECIFIED]: ["Opened here", ""],
  [RulePurpose.SSH]: ["SSH", "For you, and for files over SFTP"],
  [RulePurpose.SITES]: ["Websites", "For all your sites"],
  [RulePurpose.PANEL]: ["This panel", ""],
  [RulePurpose.DNS]: ["Domain names", "For the domains that are looked up here"],
  [RulePurpose.MAIL]: ["Mail", "From others, and for mail programs"],
  [RulePurpose.FTP]: ["FTP", "For programs that know nothing better"],
  [RulePurpose.SERVERS]: ["Other servers of yours", "They call this one"],
};

/** The rules of one purpose together, in the order in which they come, such as "80, 443, and 443 for UDP". */
export function portsOf(
  rules: readonly FirewallRule[],
): { purpose: RulePurpose; name: string; more: string; ports: string }[] {
  const by = new Map<RulePurpose, FirewallRule[]>();
  for (const r of rules) by.set(r.purpose, [...(by.get(r.purpose) ?? []), r]);
  const range = (r: FirewallRule) => portLabel(r).replace(/, (TCP|UDP)$/, "");
  return [...by].map(([purpose, all]) => {
    const [name, more] = purposes[purpose] ?? purposes[RulePurpose.UNSPECIFIED];
    const udp = all.filter((r) => r.protocol === Protocol.UDP).map(range);
    const tcp = all.filter((r) => r.protocol !== Protocol.UDP).map(range);
    const ports =
      udp.length === 0
        ? tcp.join(", ")
        : udp.join() === tcp.join()
          ? `${tcp.join(", ")}, with UDP`
          : [tcp.join(", "), `${udp.join(", ")} for UDP`].filter(Boolean).join(", and ");
    return { purpose, name, more, ports };
  });
}

/** The commands that open what another firewall closes. */
export function openingCommands(other: string, closed: FirewallRule[]): string {
  const names = closed.map((r) => {
    // ufw writes a range with a colon, and firewalld with a hyphen.
    const range = r.lastPort
      ? `${r.port}${other === "firewalld" ? "-" : ":"}${r.lastPort}`
      : r.port;
    return `${range}/${r.protocol === Protocol.UDP ? "udp" : "tcp"}`;
  });
  if (other === "firewalld") {
    const ports = names.map((n) => `--add-port=${n}`).join(" ");
    return `sudo firewall-cmd --permanent ${ports} && sudo firewall-cmd --reload`;
  }
  return names.map((n) => `sudo ufw allow ${n}`).join(" && ");
}

/** What somebody typed for a new port. */
export interface PortDraft {
  ports: string;
  protocol: "tcp" | "udp";
  from: string;
  note: string;
}

export const emptyDraft: PortDraft = { ports: "", protocol: "tcp", from: "", note: "" };

/**
 * Reads a port such as "8000", or a range such as "6000-6010". The control
 * plane checks the rest.
 */
export function readDraft(d: PortDraft): OwnPort | undefined {
  const m = /^\s*(\d{1,5})\s*(?:[-–]\s*(\d{1,5}))?\s*$/.exec(d.ports);
  if (!m) return undefined;
  return create(OwnPortSchema, {
    port: Number(m[1]),
    lastPort: m[2] ? Number(m[2]) : 0,
    protocol: d.protocol === "udp" ? Protocol.UDP : Protocol.TCP,
    from: d.from.split(/[\s,]+/).filter(Boolean),
    note: d.note.trim(),
  });
}

/** FirewallSettings with the same ports and more, or fewer. */
export function withPorts(
  settings: FirewallSettings | undefined,
  on: boolean,
  ports: OwnPort[],
): FirewallSettings {
  return create(FirewallSettingsSchema, { ...settings, on, ports });
}

export const portKey = (p: { port: number; lastPort?: number; protocol: Protocol }) =>
  `${p.protocol} ${p.port} ${p.lastPort ?? 0}`;

/** The time left as minutes and seconds, such as "1:43". */
export function timeLeft(ms: number): string {
  const s = Math.max(Math.ceil(ms / 1000), 0);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}
