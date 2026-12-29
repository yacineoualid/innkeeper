// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { ProcessKind, ProcessRunState, ProcessState, RuntimeKind } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  checkCommand,
  checkProcessName,
  checkVariableName,
  describeProcessState,
  describeRun,
  duration,
  logTime,
  memoryMiB,
  parseMemoryMiB,
  parseRuntimeKey,
  parseTimeLimitMinutes,
  processRefreshInterval,
  runtimeKey,
  runtimeLabel,
} from "./processes.ts";

describe("processes", () => {
  it("names runtimes and keeps them in forms", () => {
    expect(runtimeLabel({ kind: RuntimeKind.NODE, version: "22" })).toBe("Node.js 22");
    expect(runtimeLabel({ kind: RuntimeKind.NONE, version: "" })).toBe("No runtime");
    expect(runtimeLabel(undefined)).toBe("No runtime");
    const key = runtimeKey({ kind: RuntimeKind.PHP, version: "8.4" });
    expect(parseRuntimeKey(key)).toEqual({ kind: RuntimeKind.PHP, version: "8.4" });
    expect(parseRuntimeKey(runtimeKey(undefined))).toEqual({ kind: RuntimeKind.NONE, version: "" });
  });

  it("describes states", () => {
    expect(
      describeProcessState({
        state: ProcessState.READY,
        kind: ProcessKind.WEB,
        reason: "",
        message: "",
      }).label,
    ).toBe("Running");
    expect(
      describeProcessState({
        state: ProcessState.READY,
        kind: ProcessKind.SCHEDULED,
        reason: "",
        message: "",
      }).label,
    ).toBe("Scheduled");
    expect(
      describeProcessState({
        state: ProcessState.DEGRADED,
        kind: ProcessKind.WEB,
        reason: "HealthCheckFailing",
        message: "its health check failed",
      }),
    ).toEqual({
      label: "Degraded",
      tone: "warning",
      detail: "Its health check failed. (HealthCheckFailing)",
      output: [],
    });
    // The lines after the sentence are the process's last output.
    expect(
      describeProcessState({
        state: ProcessState.FAILED,
        kind: ProcessKind.WORKER,
        reason: "Stopped",
        message: "it stopped 5 times within 5 minutes\nline one\n  line two",
      }),
    ).toEqual({
      label: "Failed",
      tone: "danger",
      detail: "It stopped 5 times within 5 minutes. (Stopped)",
      output: ["line one", "  line two"],
    });
    expect(
      describeProcessState({
        state: ProcessState.FAILED,
        kind: ProcessKind.WEB,
        reason: "",
        message: "",
      }).detail,
    ).toBe("The server gave no details.");
    expect(
      describeProcessState({
        state: ProcessState.STOPPED,
        kind: ProcessKind.WEB,
        reason: "",
        message: "",
      }),
    ).toEqual({
      label: "Stopped",
      tone: "neutral",
      detail: "It is stopped until you start it.",
      output: [],
    });
    expect(logTime(undefined)).toBe("");
    expect(processRefreshInterval([{ state: ProcessState.APPLYING }])).toBe(3_000);
    expect(processRefreshInterval([{ state: ProcessState.READY }])).toBe(15_000);
  });

  it("describes a scheduled job's runs", () => {
    const startedAt = timestampFromMs(1_000_000);
    const run = (state: ProcessRunState, ms?: number, exitStatus?: number) =>
      describeRun({
        state,
        startedAt,
        endedAt: ms === undefined ? undefined : timestampFromMs(1_000_000 + ms),
        exitStatus,
      });
    expect(run(ProcessRunState.RUNNING)).toEqual({ label: "Running", tone: "info", detail: "" });
    expect(run(ProcessRunState.SUCCEEDED, 340, 0)).toEqual({
      label: "Succeeded",
      tone: "success",
      detail: "took 0.3 s",
    });
    expect(run(ProcessRunState.FAILED, 42_000, 7).detail).toBe("exit status 7, took 42 s");
    expect(run(ProcessRunState.FAILED, 42_000).detail).toBe("took 42 s");
    expect(run(ProcessRunState.TIMED_OUT, 3_600_000).detail).toBe(
      "ended at its time limit, took 1 h",
    );
    expect(run(ProcessRunState.OUT_OF_MEMORY, 1).label).toBe("Out of memory");
    // The server went down with it: no end.
    expect(run(ProcessRunState.STOPPED).detail).toBe("ended before it finished");
    expect(run(99 as ProcessRunState).label).toBe("Unknown");
    expect([-5, 9_990, 59_400, 59_600, 185_000, 3_599_900, 7_800_000].map(duration)).toEqual([
      "0.0 s",
      "10.0 s",
      "59 s",
      "1 min",
      "3 min 5 s",
      "1 h",
      "2 h 10 min",
    ]);
  });

  it("checks names, commands and variables as the control plane does", () => {
    expect(checkProcessName("queue-worker")).toBeUndefined();
    for (const bad of ["", "a", "Api", "1api", "api-", "api_1"])
      expect(checkProcessName(bad), bad).toBeDefined();
    expect(checkCommand("node server.js")).toBeUndefined();
    expect(checkCommand(" ")).toBe("Enter the command.");
    expect(checkCommand("a\nb")).toBe("The command must be one line.");
    expect(checkCommand("x".repeat(4097), "the build command")).toBe(
      "The build command is longer than 4 KiB.",
    );
    expect(checkVariableName("DATABASE_URL")).toBeUndefined();
    expect(checkVariableName("PORT")).toBe("PORT is set by the server itself.");
    expect(checkVariableName("1A")).toBeDefined();
  });

  it("reads memory caps and time limits", () => {
    expect(parseMemoryMiB("")).toBe(0n);
    expect(parseMemoryMiB("512")).toBe(512n * 1024n * 1024n);
    expect(parseMemoryMiB("32")).toBe("A memory cap is at least 64 MiB.");
    expect(parseMemoryMiB("1.5")).toBe("Enter a number of MiB, such as 512.");
    expect(memoryMiB(256n * 1024n * 1024n)).toBe("256");
    expect(memoryMiB(0n)).toBe("");
    expect(parseTimeLimitMinutes("")).toBe(0);
    expect(parseTimeLimitMinutes("90")).toBe(5400);
    expect(parseTimeLimitMinutes("0")).toBeTypeOf("string");
    expect(parseTimeLimitMinutes("1441")).toBeTypeOf("string");
  });
});
