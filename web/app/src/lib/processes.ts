// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type Process,
  ProcessKind,
  type ProcessRun,
  ProcessRunState,
  ProcessState,
  type Runtime,
  RuntimeKind,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { sentence } from "./format.ts";

// A project's processes: web apps, workers and scheduled jobs (ADR-0025).

export const kindLabels: Record<ProcessKind, string> = {
  [ProcessKind.UNSPECIFIED]: "Process",
  [ProcessKind.WEB]: "Web app",
  [ProcessKind.WORKER]: "Worker",
  [ProcessKind.SCHEDULED]: "Scheduled job",
};

const runtimeNames: Record<RuntimeKind, string> = {
  [RuntimeKind.UNSPECIFIED]: "",
  [RuntimeKind.NONE]: "No runtime",
  [RuntimeKind.NODE]: "Node.js",
  [RuntimeKind.PYTHON]: "Python",
  [RuntimeKind.PHP]: "PHP",
};

/** A runtime for people, such as "Node.js 22" or "No runtime". */
export function runtimeLabel(r: Pick<Runtime, "kind" | "version"> | undefined): string {
  if (!r || r.kind === RuntimeKind.NONE || r.kind === RuntimeKind.UNSPECIFIED) return "No runtime";
  return `${runtimeNames[r.kind]} ${r.version}`;
}

/** A runtime as a form's value, such as "2:22"; parseRuntimeKey reads it back. */
export function runtimeKey(r: Pick<Runtime, "kind" | "version"> | undefined): string {
  if (!r || r.kind === RuntimeKind.UNSPECIFIED) return `${RuntimeKind.NONE}:`;
  return `${r.kind}:${r.version}`;
}

export function parseRuntimeKey(key: string): { kind: RuntimeKind; version: string } {
  const [kind = "", version = ""] = key.split(":");
  return { kind: Number(kind) as RuntimeKind, version };
}

const states: Record<ProcessState, { label: string; tone: Tone }> = {
  [ProcessState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [ProcessState.WAITING]: { label: "Waiting", tone: "neutral" },
  [ProcessState.APPLYING]: { label: "Applying", tone: "info" },
  [ProcessState.READY]: { label: "Running", tone: "success" },
  [ProcessState.DEGRADED]: { label: "Degraded", tone: "warning" },
  [ProcessState.FAILED]: { label: "Failed", tone: "danger" },
  [ProcessState.STOPPED]: { label: "Stopped", tone: "neutral" },
};

/**
 * A label, a tone and a sentence for a process's state, and, for one that
 * stopped, its last lines of output, which the server sends after the
 * sentence, one per line.
 */
export function describeProcessState(p: Pick<Process, "state" | "reason" | "message" | "kind">): {
  label: string;
  tone: Tone;
  detail: string;
  output: string[];
} {
  const s = states[p.state] ?? states[ProcessState.UNSPECIFIED];
  if (p.reason === "Suspended") {
    return { label: "Suspended", tone: "neutral", detail: "", output: [] };
  }
  const label =
    p.state === ProcessState.READY && p.kind === ProcessKind.SCHEDULED ? "Scheduled" : s.label;
  if (p.state === ProcessState.DEGRADED || p.state === ProcessState.FAILED) {
    const [first = "", ...output] = p.message.split("\n");
    const msg = first.trim() ? sentence(first) : "The server gave no details.";
    return { label, tone: s.tone, detail: p.reason ? `${msg} (${p.reason})` : msg, output };
  }
  if (p.state === ProcessState.STOPPED) {
    return { label, tone: s.tone, detail: "It is stopped until you start it.", output: [] };
  }
  return { label, tone: s.tone, detail: "", output: [] };
}

/** A log line's time, to the second, in the browser's time zone. */
export function logTime(ts: Timestamp | undefined): string {
  if (!ts) return "";
  return timestampDate(ts).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

const runStates: Record<ProcessRunState, { label: string; tone: Tone; detail?: string }> = {
  [ProcessRunState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [ProcessRunState.RUNNING]: { label: "Running", tone: "info" },
  [ProcessRunState.SUCCEEDED]: { label: "Succeeded", tone: "success" },
  [ProcessRunState.FAILED]: { label: "Failed", tone: "danger" },
  [ProcessRunState.TIMED_OUT]: {
    label: "Timed out",
    tone: "danger",
    detail: "ended at its time limit",
  },
  [ProcessRunState.OUT_OF_MEMORY]: {
    label: "Out of memory",
    tone: "danger",
    detail: "ended at a memory limit",
  },
  [ProcessRunState.STOPPED]: {
    label: "Stopped",
    tone: "neutral",
    detail: "ended before it finished",
  },
};

/** A label, a tone and the details of a scheduled job's run: how it ended and how long it took. */
export function describeRun(
  run: Pick<ProcessRun, "state" | "startedAt" | "endedAt" | "exitStatus">,
): { label: string; tone: Tone; detail: string } {
  const s = runStates[run.state] ?? runStates[ProcessRunState.UNSPECIFIED];
  const parts: string[] = [];
  if (s.detail) parts.push(s.detail);
  if (run.state === ProcessRunState.FAILED && run.exitStatus !== undefined)
    parts.push(`exit status ${run.exitStatus}`);
  if (run.startedAt && run.endedAt) {
    const ms = timestampDate(run.endedAt).getTime() - timestampDate(run.startedAt).getTime();
    parts.push(`took ${duration(ms)}`);
  }
  return { label: s.label, tone: s.tone, detail: parts.join(", ") };
}

/** A length of time for people, such as "0.3 s", "42 s", "3 min 5 s" or "2 h 10 min". */
export function duration(ms: number): string {
  if (ms < 10_000) return `${(Math.max(ms, 0) / 1000).toFixed(1)} s`;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  const join = (a: number, unit: string, b: number, small: string) =>
    b ? `${a} ${unit} ${b} ${small}` : `${a} ${unit}`;
  if (s < 3600) return join(Math.floor(s / 60), "min", s % 60, "s");
  const min = Math.round(s / 60);
  return join(Math.floor(min / 60), "h", min % 60, "min");
}

const moving = new Set([ProcessState.WAITING, ProcessState.APPLYING]);

/** How often to refresh a project's processes: often while one is being applied. */
export function processRefreshInterval(items: Pick<Process, "state">[]): number {
  return items.some((p) => moving.has(p.state)) ? 3_000 : 15_000;
}

/** Why a process's name is not valid, or undefined (as the control plane checks it). */
export function checkProcessName(name: string): string | undefined {
  if (!/^[a-z][a-z0-9-]{0,30}[a-z0-9]$/.test(name)) {
    return "Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter and not ending with a hyphen.";
  }
  return undefined;
}

/** Why a command line is not valid, or undefined. */
export function checkCommand(cmd: string, what = "the command"): string | undefined {
  if (cmd.trim() === "") return `Enter ${what}.`;
  if (/[\r\n\0]/.test(cmd)) return `${sentence(what).slice(0, -1)} must be one line.`;
  if (new TextEncoder().encode(cmd).length > 4096)
    return `${sentence(what).slice(0, -1)} is longer than 4 KiB.`;
  return undefined;
}

const reserved = [
  "PORT",
  "HOST",
  "PATH",
  "HOME",
  "USER",
  "LOGNAME",
  "SHELL",
  "PWD",
  "TERM",
  "LANG",
];

/** Why an environment variable's name is not valid, or undefined. */
export function checkVariableName(name: string): string | undefined {
  if (!/^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(name)) {
    return "Use letters, digits and underscores, not starting with a digit.";
  }
  if (reserved.includes(name) || name.startsWith("INNKEEPER_"))
    return `${name} is set by the server itself.`;
  return undefined;
}

const MiB = 1024n * 1024n;

/**
 * A memory cap typed in MiB: 0n for none (an empty field), the bytes, or a
 * message saying why it is not valid.
 */
export function parseMemoryMiB(text: string): bigint | string {
  const t = text.trim();
  if (t === "") return 0n;
  if (!/^\d+$/.test(t)) return "Enter a number of MiB, such as 512.";
  const n = BigInt(t);
  if (n < 64n) return "A memory cap is at least 64 MiB.";
  return n * MiB;
}

/** A memory cap in MiB for the form; "" for none. */
export function memoryMiB(bytes: bigint): string {
  return bytes === 0n ? "" : String(bytes / MiB);
}

/** A time limit typed in minutes: the seconds, or a message. */
export function parseTimeLimitMinutes(text: string): number | string {
  const t = text.trim();
  if (t === "") return 0;
  if (!/^\d+$/.test(t)) return "Enter a number of minutes.";
  const n = Number(t);
  if (n < 1 || n > 1440) return "A time limit is from 1 minute to 1,440 (a day).";
  return n * 60;
}
