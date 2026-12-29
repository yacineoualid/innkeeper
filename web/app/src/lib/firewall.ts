// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  type FirewallRule,
  type FirewallSettings,
  FirewallSettingsSchema,
  FirewallState,
  type OwnPort,
  OwnPortSchema,
  Protocol,
  RulePurpose,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

/** A port or a range with its protocol, such as "6000–6010, UDP". */
export function portLabel(p: { port: number; lastPort?: number; protocol: Protocol }): string {
  const range = p.lastPort && p.lastPort !== p.port ? `${p.port}–${p.lastPort}` : `${p.port}`;
  return `${range}, ${p.protocol === Protocol.UDP ? "UDP" : "TCP"}`;
}

const purposes: Record<RulePurpose, string> = {
  [RulePurpose.UNSPECIFIED]: "Opened here",
  [RulePurpose.SSH]: "SSH",
  [RulePurpose.SITES]: "Your sites",
  [RulePurpose.PANEL]: "This panel",
  [RulePurpose.DNS]: "Your domains' DNS",
  [RulePurpose.MAIL]: "Your domains' mail",
  [RulePurpose.FTP]: "FTP",
  [RulePurpose.SERVERS]: "Other servers",
};

export const purposeName = (p: RulePurpose) => purposes[p] ?? purposes[RulePurpose.UNSPECIFIED];

const states: Record<FirewallState, { label: string; tone: Tone }> = {
  [FirewallState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [FirewallState.APPLYING]: { label: "Applying", tone: "neutral" },
  [FirewallState.ON]: { label: "On", tone: "success" },
  [FirewallState.OFF]: { label: "Off", tone: "warning" },
  [FirewallState.OTHER]: { label: "Another one runs", tone: "neutral" },
  [FirewallState.UNDECIDED]: { label: "Off", tone: "warning" },
  [FirewallState.OFF_THERE]: { label: "Off", tone: "warning" },
  [FirewallState.FAILED]: { label: "Failed", tone: "danger" },
};

export const describeFirewall = (s: FirewallState) =>
  states[s] ?? states[FirewallState.UNSPECIFIED];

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
