// SPDX-License-Identifier: AGPL-3.0-only

import { type Job, JobState } from "@innkeeper/api";

/** The choices of the Jobs page's filter, with the states each one shows. */
export const jobFilters = [
  { id: "all", label: "All jobs", states: [] },
  {
    id: "failing",
    label: "Failing",
    states: [JobState.RETRYABLE, JobState.DISCARDED],
  },
  {
    id: "waiting",
    label: "Waiting",
    states: [JobState.AVAILABLE, JobState.SCHEDULED, JobState.PENDING],
  },
  { id: "running", label: "Running", states: [JobState.RUNNING] },
  { id: "completed", label: "Completed", states: [JobState.COMPLETED] },
  { id: "cancelled", label: "Cancelled", states: [JobState.CANCELLED] },
] as const satisfies readonly { id: string; label: string; states: readonly JobState[] }[];

export type JobFilterId = (typeof jobFilters)[number]["id"];

/** The states that a filter shows; all states for an unknown filter. */
export function filterStates(id: string): JobState[] {
  return [...(jobFilters.find((f) => f.id === id)?.states ?? [])];
}

export type Tone = "neutral" | "info" | "success" | "warning" | "danger";

const states: Record<JobState, { label: string; tone: Tone }> = {
  [JobState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [JobState.AVAILABLE]: { label: "Waiting", tone: "neutral" },
  [JobState.SCHEDULED]: { label: "Scheduled", tone: "neutral" },
  [JobState.PENDING]: { label: "On hold", tone: "neutral" },
  [JobState.RUNNING]: { label: "Running", tone: "info" },
  [JobState.RETRYABLE]: { label: "Failed, will retry", tone: "warning" },
  [JobState.COMPLETED]: { label: "Completed", tone: "success" },
  [JobState.CANCELLED]: { label: "Cancelled", tone: "neutral" },
  [JobState.DISCARDED]: { label: "Failed", tone: "danger" },
};

/** A label and a colour tone for a job state. */
export function describeState(state: JobState): { label: string; tone: Tone } {
  return states[state] ?? states[JobState.UNSPECIFIED];
}

/** Whether staff can cancel the job: anything that has not finished. */
export function canCancel(job: Job): boolean {
  return job.finalizedAt === undefined && job.state !== JobState.UNSPECIFIED;
}

/** Whether a retry button is worth showing: the job failed or was stopped. */
export function offersRetry(job: Job): boolean {
  return (
    job.state === JobState.RETRYABLE ||
    job.state === JobState.DISCARDED ||
    job.state === JobState.CANCELLED
  );
}

/** A short sentence for what a job does, from its kind and arguments. */
export function describeJob(job: Job): string {
  switch (job.kind) {
    case "cleanup":
      return "Housekeeping";
    case "event": {
      const args = parseJson(job.argsJson);
      const subscriber = stringAt(args, "subscriber");
      const type = stringAt(objectAt(args, "event"), "type");
      if (type && subscriber) return `Deliver ${type} to ${subscriber}`;
      return "Deliver an event";
    }
    default:
      return job.kind;
  }
}

/** The message of the job's last failed attempt, if any. */
export function lastError(job: Job): string | undefined {
  return job.errors.at(-1)?.message;
}

/** JSON laid out for reading, or the text itself if it is not JSON. */
export function prettyJson(text: string): string {
  const value = parseJson(text);
  return value === undefined ? text : JSON.stringify(value, null, 2);
}

function parseJson(text: string): unknown {
  if (!text) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

function objectAt(value: unknown, key: string): unknown {
  return typeof value === "object" && value !== null
    ? (value as Record<string, unknown>)[key]
    : undefined;
}

function stringAt(value: unknown, key: string): string | undefined {
  const v = objectAt(value, key);
  return typeof v === "string" ? v : undefined;
}
