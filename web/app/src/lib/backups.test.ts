// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  BackupPlaceSchema,
  BackupRetentionSchema,
  BackupSchema,
  BackupState,
  OldVersions,
  RestoreSchema,
  RestoreState,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  backupSize,
  describeBackupState,
  describeItem,
  describeRetention,
  goesOn,
  mailBack,
  onlyMail,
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

  it("says what came back into mailboxes", () => {
    const mailbox = { item: { case: "mailbox" as const, value: { address: "anna@example.com" } } };
    const r = create(RestoreSchema, { state: RestoreState.RUNNING, items: [mailbox] });
    expect(mailBack(r)).toBe("");
    expect(mailBack({ ...r, state: RestoreState.SUCCEEDED })).toBe("No message was missing.");
    expect(mailBack({ ...r, state: RestoreState.SUCCEEDED, messages: 1204n })).toBe(
      "1,204 messages came back.",
    );
    expect(mailBack({ ...r, state: RestoreState.SUCCEEDED, items: [], messages: 0n })).toBe("");
    expect(onlyMail(r.items)).toBe(true);
    expect(onlyMail([])).toBe(false);
    expect(r.items.map(describeItem)).toEqual(["the mail of anna@example.com"]);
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
