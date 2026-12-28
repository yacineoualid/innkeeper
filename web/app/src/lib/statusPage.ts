// SPDX-License-Identifier: AGPL-3.0-only

import { type StatusEntry, StatusPart, StatusState } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatTime } from "./format.ts";

/** What visitors use of a server, as the status page has it (ADR-0055), in its order. */
export const statusParts: [StatusPart, string][] = [
  [StatusPart.SITES, "Websites"],
  [StatusPart.EMAIL, "Email"],
  [StatusPart.DATABASES, "Databases"],
  [StatusPart.PANEL, "The panel"],
  [StatusPart.NAME_SERVERS, "Name servers"],
];

export const statusStates: Record<StatusState, { label: string; tone: Tone }> = {
  [StatusState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [StatusState.WORKS]: { label: "Works", tone: "success" },
  [StatusState.WORKED_ON]: { label: "Work", tone: "info" },
  [StatusState.TROUBLE]: { label: "Has trouble", tone: "warning" },
  [StatusState.AWAY]: { label: "Away", tone: "danger" },
};

export const partsOf = (e: StatusEntry) =>
  statusParts
    .filter(([p]) => e.parts.includes(p))
    .map(([, name]) => name)
    .join(", ");

/** From when to when an entry is. */
export const timesOf = (e: StatusEntry) =>
  e.endsAt
    ? `From ${formatTime(e.beganAt)} until ${formatTime(e.endsAt)}`
    : `Since ${formatTime(e.beganAt)}`;
