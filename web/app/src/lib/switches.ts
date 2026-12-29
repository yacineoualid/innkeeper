// SPDX-License-Identifier: AGPL-3.0-only

import { durationMs, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  DomainPlace,
  type Move,
  MoveState,
  type Switch,
  type SwitchDomain,
  SwitchJob,
  SwitchState,
  SwitchStep,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatTime } from "./format.ts";

/** Whether something is done for it now, or as soon as its turn comes. */
export const switchGoesOn = (s: Switch | undefined) =>
  s?.state === SwitchState.RUNNING || (s?.state === SwitchState.WAITING && !s.notBefore);

/** Whether only the records are read or got ready. Nobody notices that. */
const isRead = (s: Switch | undefined) => s?.job === SwitchJob.READ || s?.job === SwitchJob.READY;

/** Whether a switch waits for a time that somebody chose, or for its turn. */
export const switchWaits = (s: Switch | undefined) =>
  s?.state === SwitchState.WAITING && !isRead(s);

/** Whether somebody has to look at it: it did not work, or not all of it. */
export const switchTrouble = (s: Switch | undefined) =>
  s?.state === SwitchState.FAILED && !isRead(s);

/** Whether the switch itself is under way, or that back. */
export const isSwitching = (s: Switch | undefined) =>
  s?.state === SwitchState.RUNNING && !isRead(s);

/** Whether a project is here, and waits for its switch. */
export const canSwitch = (m: Move | undefined) =>
  m !== undefined &&
  m.oldServerId !== "" &&
  !m.projectRemoved &&
  !m.switch?.here &&
  !isSwitching(m.switch) &&
  !switchWaits(m.switch) &&
  (m.state === MoveState.MOVED || m.again);

/** Whether somebody can take it back. */
export const canCancel = (s: Switch | undefined) =>
  s !== undefined &&
  ((s.job === SwitchJob.SWITCH && s.state === SwitchState.WAITING) ||
    (s.job === SwitchJob.SWITCH && s.state === SwitchState.RUNNING && !s.here));

/** Whether its project was live here before somebody went back. */
export const wasLive = (m: Move | undefined) => !!m?.switch?.backAt && !m.switch.here;

/** What there is to say of a switch in a list; nothing if nobody wanted one yet. */
export function describeSwitch(s: Switch | undefined): { label: string; tone: Tone } | undefined {
  if (!s) return undefined;
  if (isSwitching(s)) {
    if (s.step === SwitchStep.FREE && !s.here && s.job === SwitchJob.SWITCH) {
      return { label: "The old site goes on", tone: "warning" };
    }
    return s.job === SwitchJob.BACK
      ? { label: "Goes back", tone: "info" }
      : { label: "Is switched over", tone: "info" };
  }
  if (switchWaits(s)) {
    return {
      label: s.notBefore ? `Switch at ${formatTime(s.notBefore)}` : "Waits for its switch",
      tone: "info",
    };
  }
  if (s.here) {
    return s.state === SwitchState.FAILED
      ? { label: s.led ? "Look at its switch" : "Not led on", tone: "danger" }
      : { label: "Switched over", tone: "success" };
  }
  if (switchTrouble(s)) {
    return { label: "Switch did not work", tone: "danger" };
  }
  if (s.backAt) return { label: "Gone back", tone: "warning" };
  if (s.readyAt) return { label: "Ready", tone: "neutral" };
  return undefined;
}

export interface Step {
  step: SwitchStep;
  text: string;
}

const steps: Partial<Record<SwitchJob, Step[]>> = {
  [SwitchJob.READY]: [
    { step: SwitchStep.READ, text: "Read its DNS records on the old server" },
    { step: SwitchStep.SHORTEN, text: "Have others remember them for five minutes only" },
  ],
  [SwitchJob.SWITCH]: [
    { step: SwitchStep.READ, text: "Read its DNS records on the old server" },
    { step: SwitchStep.CHANGES, text: "Fetch what has changed, while the old sites go on" },
    { step: SwitchStep.PAUSE, text: "Have the old sites show One moment, and stop the old jobs" },
    { step: SwitchStep.LAST_COPY, text: "Make the last copy" },
    { step: SwitchStep.CHECK, text: "Look whether the sites here answer" },
    { step: SwitchStep.OPEN, text: "Open the project here" },
    { step: SwitchStep.LEAD, text: "Have the old server lead visitors and mail here" },
    { step: SwitchStep.RECORDS, text: "Change the DNS records on the old server" },
    { step: SwitchStep.LAST_MAIL, text: "Fetch the mail of these minutes" },
  ],
  [SwitchJob.LEAD]: [
    { step: SwitchStep.READ, text: "Read its DNS records on the old server" },
    { step: SwitchStep.LEAD, text: "Have the old server lead visitors and mail here" },
    { step: SwitchStep.RECORDS, text: "Change the DNS records on the old server" },
    { step: SwitchStep.LAST_MAIL, text: "Fetch the mail of these minutes" },
  ],
  [SwitchJob.BACK]: [
    { step: SwitchStep.READ, text: "Look whether the old server answers" },
    { step: SwitchStep.CLOSE, text: "Close the project here" },
    { step: SwitchStep.FREE, text: "Have the old sites and jobs go on" },
    { step: SwitchStep.RECORDS_BACK, text: "Put the DNS records back" },
  ],
};

/** The steps of what goes on, and at which of them it is; -1 for one that is not among them. */
export function stepsOf(s: Switch): { all: Step[]; at: number } {
  const all = steps[s.job] ?? [];
  return { all, at: all.findIndex((x) => x.step === s.step) };
}

/** How long visitors read that the site is moving. */
export function pauseWords(s: Switch): string {
  if (!s.paused) return "";
  const seconds = Math.round(durationMs(s.paused) / 1000);
  if (seconds < 60) return `${seconds} seconds`;
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  const m = `${minutes} ${minutes === 1 ? "minute" : "minutes"}`;
  return rest === 0 ? m : `${m} and ${rest} ${rest === 1 ? "second" : "seconds"}`;
}

/** Whether everybody has noticed by now that the records are to be remembered for a short time. */
export const isNoticed = (s: Switch, now = Date.now()) =>
  s.noticedAt !== undefined && timestampDate(s.noticedAt).getTime() <= now;

const placeWords: Record<DomainPlace, string> = {
  [DomainPlace.UNSPECIFIED]: "nobody answers",
  [DomainPlace.HERE]: "here",
  [DomainPlace.OLD]: "the old server",
  [DomainPlace.ELSE]: "elsewhere",
  [DomainPlace.NONE]: "nowhere",
};

export const placeOf = (p: DomainPlace) => placeWords[p] ?? placeWords[DomainPlace.UNSPECIFIED];

/** Whether all of a domain leads here, so that it needs the old server no longer. */
export const isDone = (d: SwitchDomain) =>
  d.web !== DomainPlace.OLD &&
  d.servers !== DomainPlace.OLD &&
  (!d.hasMail || d.mail !== DomainPlace.OLD);
