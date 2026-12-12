// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { AccountSchema, AccountState, LimitsSchema, ServerSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  checkName,
  describeLimits,
  describeServer,
  describeState,
  draftFrom,
  formatCpu,
  limitsFrom,
  refreshInterval,
  sameLimits,
  stateDetail,
} from "./hosting.ts";

const limits = create(LimitsSchema, { cpuPercent: 150, memoryBytes: 2n << 30n, processes: 80 });

describe("checkName", () => {
  it.each([
    ["shop", undefined],
    ["a2b", undefined],
    ["abcdefghijklmnop", undefined],
    ["", "Enter a name."],
    ["ab", "Use 3 to 16 lowercase letters and digits, starting with a letter."],
    ["abcdefghijklmnopq", "Use 3 to 16 lowercase letters and digits, starting with a letter."],
    ["1shop", "Use 3 to 16 lowercase letters and digits, starting with a letter."],
    ["Shop", "Use 3 to 16 lowercase letters and digits, starting with a letter."],
    ["my-shop", "Use 3 to 16 lowercase letters and digits, starting with a letter."],
  ])("%j", (name, want) => {
    expect(checkName(name)).toBe(want);
  });
});

describe("limits", () => {
  it("describes them", () => {
    expect(describeLimits(limits)).toBe("1.5 CPUs · 2.0 GiB memory · 80 processes");
    expect(describeLimits(undefined)).toBe("");
    expect(formatCpu(100)).toBe("1 CPU");
    expect(formatCpu(50)).toBe("0.5 CPU");
    expect(formatCpu(6400)).toBe("64 CPUs");
  });

  it("round-trips through a draft", () => {
    const draft = draftFrom(limits);
    expect(draft).toEqual({ cpuPercent: "150", memoryMiB: "2048", processes: "80" });
    const back = limitsFrom(draft);
    expect("limits" in back && sameLimits(back.limits, limits)).toBe(true);
    expect(draftFrom(undefined)).toEqual({ cpuPercent: "", memoryMiB: "", processes: "" });
  });

  it.each([
    [{ cpuPercent: "5", memoryMiB: "1024", processes: "100" }, /^CPU must/],
    [{ cpuPercent: "1.5", memoryMiB: "1024", processes: "100" }, /^CPU must/],
    [{ cpuPercent: "100", memoryMiB: "", processes: "100" }, /^Memory must/],
    [{ cpuPercent: "100", memoryMiB: "262145", processes: "100" }, /^Memory must/],
    [{ cpuPercent: "100", memoryMiB: "1024", processes: "10001" }, /^Processes must/],
  ])("refuses %j", (draft, error) => {
    const got = limitsFrom(draft);
    expect("error" in got && got.error).toMatch(error);
  });

  it("compares them", () => {
    expect(sameLimits(limits, create(LimitsSchema, { ...limits }))).toBe(true);
    expect(sameLimits(limits, create(LimitsSchema, { ...limits, processes: 81 }))).toBe(false);
  });
});

describe("states", () => {
  it("labels each state", () => {
    expect(describeState(AccountState.READY)).toEqual({ label: "Ready", tone: "success" });
    expect(describeState(AccountState.FAILED)).toEqual({ label: "Failed", tone: "danger" });
    expect(describeState(99 as AccountState).label).toBe("Unknown");
  });

  it("refreshes faster while a change is on its way", () => {
    const at = (state: AccountState) => create(AccountSchema, { state });
    expect(refreshInterval([])).toBe(15_000);
    expect(refreshInterval([at(AccountState.READY), at(AccountState.FAILED)])).toBe(15_000);
    expect(refreshInterval([at(AccountState.READY), at(AccountState.APPLYING)])).toBe(3_000);
    expect(refreshInterval([at(AccountState.REMOVING)])).toBe(3_000);
  });

  it("explains what the server reported", () => {
    const failed = create(AccountSchema, {
      state: AccountState.FAILED,
      reason: "NameTaken",
      message: "a user named shop already exists",
    });
    expect(stateDetail(failed)).toBe("A user named shop already exists. (NameTaken)");
    expect(stateDetail(create(AccountSchema, { state: AccountState.READY }))).toBeUndefined();
    expect(
      stateDetail(create(AccountSchema, { state: AccountState.APPLYING, nodeName: "web-1" })),
    ).toMatch(/^Waiting for web-1/);
  });
});

describe("describeServer", () => {
  it("says whether it is online and how full it is", () => {
    expect(describeServer(create(ServerSchema, { name: "web-1", online: true, accounts: 1 }))).toBe(
      "web-1 (online, 1 account)",
    );
    expect(describeServer(create(ServerSchema, { name: "web-2", accounts: 0 }))).toBe(
      "web-2 (offline, 0 accounts)",
    );
  });
});
