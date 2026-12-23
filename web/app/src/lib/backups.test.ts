// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  BackupPlaceSchema,
  BackupRetentionSchema,
  BackupSchema,
  BackupState,
  OldVersions,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  backupSize,
  describeBackupState,
  describeRetention,
  goesOn,
  placeAdvice,
} from "./backups.ts";

describe("backups", () => {
  it("says what a backup holds", () => {
    const b = create(BackupSchema, {
      state: BackupState.SUCCEEDED,
      files: 1204n,
      bytes: 64n << 20n,
      addedBytes: 1536n,
    });
    expect(backupSize(b)).toBe("1,204 files, 64.0 MiB; 1.5 KiB added");
    expect(backupSize({ ...b, files: 1n })).toContain("1 file,");
    expect(backupSize({ ...b, state: BackupState.FAILED })).toBe("");
    expect(goesOn(b)).toBe(false);
    expect(goesOn({ ...b, state: BackupState.WAITING })).toBe(true);
    expect(describeBackupState(99 as BackupState).label).toBe("Unknown");
  });

  it("says how long backups are kept", () => {
    expect(describeRetention(undefined)).toBe(
      "Every backup for 7 days, then one a week for 4 weeks, then one a month for 6 months",
    );
    expect(describeRetention(create(BackupRetentionSchema, { days: 1, months: 1 }))).toBe(
      "Every backup for 1 day, then one a month for 1 month",
    );
  });

  it("warns of what a place does not protect from", () => {
    expect(placeAdvice(create(BackupPlaceSchema, { name: "/x", sameDisk: true }))[0]).toContain(
      "same disk",
    );
    expect(
      placeAdvice(create(BackupPlaceSchema, { oldVersions: OldVersions.NOT_KEPT }))[0],
    ).toContain("does not keep old versions");
    expect(placeAdvice(create(BackupPlaceSchema, { oldVersions: OldVersions.KEPT }))).toEqual([]);
    expect(placeAdvice(create(BackupPlaceSchema, {}))).toEqual([]);
  });
});
