// SPDX-License-Identifier: AGPL-3.0-only

import {
  UpdateResult,
  type UpdateRun,
  type UpdateRunServer,
  UpdateStep,
  type Updates,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

/** Whether an update goes on. */
export function goesOn(run: UpdateRun | undefined): boolean {
  return run !== undefined && run.endedAt === undefined;
}

export type Progress = "done" | "now" | "next" | "failed";

export interface Line {
  text: string;
  progress: Progress;
}

const steps: [UpdateStep, string][] = [
  [UpdateStep.LOOK, "Look whether it can be done"],
  [UpdateStep.LOAD, "Load it, and check who made it"],
  [UpdateStep.INSTALL, "Install it. The panel is away for some seconds"],
  [UpdateStep.CHECK, "Look whether all is well"],
];

/** What an update does on the server of the panel, and how far it is. */
export function linesOf(run: UpdateRun, server: UpdateRunServer, before: string): Line[] {
  const at = steps.findIndex(([step]) => step === server.step);
  const lines: Line[] = steps.map(([, text], i) => {
    if (server.result === UpdateResult.INSTALLED) return { text, progress: "done" };
    if (server.step === UpdateStep.BACK) return { text, progress: i < 2 ? "done" : "next" };
    if (i === at) return { text, progress: server.result ? "failed" : "now" };
    return { text, progress: i < at ? "done" : "next" };
  });
  if (server.step === UpdateStep.BACK) {
    // Whether it was the installation that failed or the look afterwards is
    // in the reason.
    lines.splice(2, 2, { text: "Install it", progress: "failed" });
    lines.push({ text: `Go back to ${before}`, progress: backProgress(server.result) });
  }
  if (run.backingUp) return [{ text: "Back up Innkeeper itself", progress: "now" }, ...lines];
  return lines;
}

function backProgress(result: UpdateResult): Progress {
  switch (result) {
    case UpdateResult.UNSPECIFIED:
      return "now";
    case UpdateResult.WENT_BACK:
      return "done";
    default:
      return "failed";
  }
}

/** How an update ended, or that it goes on, in a word or two. */
export function standing(result: UpdateResult): { label: string; tone: Tone } {
  switch (result) {
    case UpdateResult.INSTALLED:
      return { label: "Installed", tone: "success" };
    case UpdateResult.REFUSED:
      return { label: "Not installed", tone: "warning" };
    case UpdateResult.WENT_BACK:
      return { label: "Went back", tone: "warning" };
    case UpdateResult.BROKEN:
      return { label: "Needs attention", tone: "danger" };
    default:
      return { label: "Under way", tone: "info" };
  }
}

/** The servers that run an older version than the control plane. */
export function behind(updates: Updates): string[] {
  return updates.servers.filter((s) => s.behind).map((s) => s.name);
}

/** Names for people: "a", "a and b", "a, b and c". */
export function names(list: string[]): string {
  if (list.length < 2) return list.join("");
  return `${list.slice(0, -1).join(", ")} and ${list[list.length - 1]}`;
}
