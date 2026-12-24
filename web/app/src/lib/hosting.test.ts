// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { AccountSchema, AccountState, LimitsSchema, ServerSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  byDiskSpace,
  checkName,
  describeDisk,
  describeFiles,
  describeLimits,
  describeServer,
  describeState,
  diskLeft,
  draftFrom,
  formatCpu,
  isDiskLimitIdle,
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
    expect(draft).toEqual({ cpuPercent: "150", memoryMiB: "2048", processes: "80", diskGiB: "" });
    const back = limitsFrom(draft);
    expect("limits" in back && sameLimits(back.limits, limits)).toBe(true);
    expect(draftFrom(undefined)).toEqual({
      cpuPercent: "",
      memoryMiB: "",
      processes: "",
      diskGiB: "",
    });
  });

  it("takes disk space in GiB, or none for no limit", () => {
    const draft = { ...draftFrom(limits), diskGiB: "1.5" };
    const parsed = limitsFrom(draft);
    if ("error" in parsed) throw new Error(parsed.error);
    expect(parsed.limits.diskBytes).toBe(1536n << 20n);
    expect(draftFrom(parsed.limits).diskGiB).toBe("1.5");
    expect(sameLimits(parsed.limits, limits)).toBe(false);
    // An empty field takes the limit away, and is not left out.
    const none = limitsFrom({ ...draft, diskGiB: " " });
    expect("limits" in none && none.limits.diskBytes).toBe(0n);
    for (const diskGiB of ["0", "0.1", "-5", "ten", "1048577"]) {
      const got = limitsFrom({ ...draft, diskGiB });
      expect("error" in got && got.error).toMatch(/^Disk space must be a number from 0.25/);
    }
  });

  it.each([
    [{ cpuPercent: "5", memoryMiB: "1024", processes: "100" }, /^CPU must/],
    [{ cpuPercent: "1.5", memoryMiB: "1024", processes: "100" }, /^CPU must/],
    [{ cpuPercent: "100", memoryMiB: "", processes: "100" }, /^Memory must/],
    [{ cpuPercent: "100", memoryMiB: "262145", processes: "100" }, /^Memory must/],
    [{ cpuPercent: "100", memoryMiB: "1024", processes: "10001" }, /^Processes must/],
  ])("refuses %j", (draft, error) => {
    const got = limitsFrom({ ...draft, diskGiB: "" });
    expect("error" in got && got.error).toMatch(error);
  });

  it("compares them", () => {
    expect(sameLimits(limits, create(LimitsSchema, { ...limits }))).toBe(true);
    expect(sameLimits(limits, create(LimitsSchema, { ...limits, processes: 81 }))).toBe(false);
  });
});

describe("disk space", () => {
  const account = (diskGiB: bigint, disk?: { used: bigint; files?: bigint }) =>
    create(AccountSchema, {
      limits: { diskBytes: diskGiB << 30n },
      disk: disk && {
        usedBytes: disk.used,
        files: disk.files ?? 10n,
        filesLimit: diskGiB && 65536n,
      },
    });

  it("says what is used and what is allowed", () => {
    expect(describeDisk(account(10n, { used: 3n << 30n }))).toBe("3.0 GiB of 10.0 GiB");
    expect(describeDisk(account(0n, { used: 3n << 20n }))).toBe("3.0 MiB, no limit");
    expect(describeDisk(account(10n))).toBe("Up to 10.0 GiB");
    expect(describeDisk(account(0n))).toBe("No limit");
  });

  it("says what a limit leaves", () => {
    expect(diskLeft(account(1n, { used: 1n << 29n }))).toBe(1n << 29n);
    expect(diskLeft(account(1n, { used: 1n << 31n }))).toBe(0n);
    expect(diskLeft(account(0n, { used: 1n }))).toBeUndefined();
    expect(diskLeft(account(1n))).toBeUndefined();
  });

  it("speaks of files only when they run out first", () => {
    expect(describeFiles(account(1n, { used: 1n << 20n, files: 60000n }))).toBe(
      "60,000 of 65,536 files and folders",
    );
    expect(describeFiles(account(1n, { used: 1n << 30n, files: 60000n }))).toBeUndefined();
    expect(describeFiles(account(1n, { used: 1n << 20n, files: 100n }))).toBeUndefined();
    expect(describeFiles(account(0n, { used: 1n << 20n, files: 60000n }))).toBeUndefined();
  });

  it("knows a limit that does not hold yet", () => {
    expect(isDiskLimitIdle(account(1n))).toBe(true);
    expect(isDiskLimitIdle(account(0n))).toBe(false);
    expect(isDiskLimitIdle({ ...account(1n), diskLimited: true })).toBe(false);
  });

  it("sorts by it", () => {
    const [a, b, c] = [account(0n), account(0n, { used: 1n }), account(0n, { used: 5n })];
    expect(byDiskSpace([a, b, c])).toEqual([c, b, a]);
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
