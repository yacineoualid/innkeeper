// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { JobErrorSchema, JobSchema, JobState } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  canCancel,
  describeJob,
  describeState,
  filterStates,
  lastError,
  offersRetry,
  prettyJson,
} from "./jobs.ts";

const job = (init: Parameters<typeof create<typeof JobSchema>>[1]) => create(JobSchema, init);

describe("jobs", () => {
  it("describes jobs by kind", () => {
    expect(describeJob(job({ kind: "cleanup" }))).toBe("Housekeeping");
    expect(
      describeJob(
        job({
          kind: "event",
          argsJson: '{"subscriber": "mailer", "event": {"type": "invoice.paid"}}',
        }),
      ),
    ).toBe("Deliver invoice.paid to mailer");
    expect(describeJob(job({ kind: "event", argsJson: "not json" }))).toBe("Deliver an event");
    expect(describeJob(job({ kind: "dns.sync" }))).toBe("dns.sync");
  });

  it("maps filters to states", () => {
    expect(filterStates("all")).toEqual([]);
    expect(filterStates("failing")).toEqual([JobState.RETRYABLE, JobState.DISCARDED]);
    expect(filterStates("nonsense")).toEqual([]);
  });

  it("offers retry and cancel where they make sense", () => {
    const failed = job({ state: JobState.DISCARDED, finalizedAt: { seconds: 1n } });
    const waiting = job({ state: JobState.AVAILABLE });
    const done = job({ state: JobState.COMPLETED, finalizedAt: { seconds: 1n } });
    const retrying = job({ state: JobState.RETRYABLE });
    expect([failed, waiting, done, retrying].map(offersRetry)).toEqual([true, false, false, true]);
    expect([failed, waiting, done, retrying].map(canCancel)).toEqual([false, true, false, true]);
  });

  it("labels states", () => {
    expect(describeState(JobState.DISCARDED)).toEqual({ label: "Failed", tone: "danger" });
    expect(describeState(99 as JobState).label).toBe("Unknown");
  });

  it("finds the last error and lays out JSON", () => {
    const j = job({
      errors: [
        create(JobErrorSchema, { attempt: 1, message: "first" }),
        create(JobErrorSchema, { attempt: 2, message: "second" }),
      ],
    });
    expect(lastError(j)).toBe("second");
    expect(lastError(job({}))).toBeUndefined();
    expect(prettyJson('{"a":1}')).toBe('{\n  "a": 1\n}');
    expect(prettyJson("plain")).toBe("plain");
    expect(prettyJson("")).toBe("");
  });
});
