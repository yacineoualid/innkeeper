// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { MailboxSchema, MailRecordPurpose, MailState, MailUse } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  addressesFrom,
  byFullness,
  describeContents,
  describeLearned,
  describeMailState,
  describeMailUse,
  isNeeded,
  mailRefreshInterval,
  nameOf,
  recordPurposes,
  sizeFrom,
  sizeText,
} from "./mail.ts";

describe("mail", () => {
  it("reads and writes sizes", () => {
    expect(sizeText(1n << 30n)).toBe("1");
    expect(sizeText(50n << 20n)).toBe("0.05");
    expect(sizeFrom("1")).toEqual({ bytes: 1n << 30n });
    expect(sizeFrom(" 0,5 ")).toEqual({ bytes: 1n << 29n });
    for (const bad of ["", "much", "0", "-1", "1025"])
      expect(sizeFrom(bad)).toHaveProperty("error");
  });

  it("reads addresses however they are parted", () => {
    expect(addressesFrom("a@example.com\nb@example.com, c@example.com;\n\n")).toEqual([
      "a@example.com",
      "b@example.com",
      "c@example.com",
    ]);
    expect(nameOf("anna@example.com")).toBe("anna");
  });

  it("describes domains", () => {
    expect(describeContents(0, 0)).toBe("No mailboxes");
    expect(describeContents(1, 1)).toBe("1 mailbox, 1 address that leads to others");
    expect(describeContents(3, 2)).toBe("3 mailboxes, 2 addresses that lead to others");
    expect(describeMailUse(MailUse.NO_LONGER).tone).toBe("warning");
    expect(describeMailState(MailState.APPLYING).label).toBe("Applying");
    expect(mailRefreshInterval([{ state: MailState.APPLYING }])).toBeLessThan(
      mailRefreshInterval([{ state: MailState.READY }]),
    );
  });

  it("says what the spam filter learned", () => {
    expect(describeLearned(0n, 0n, 200)).toContain("learned nothing yet");
    expect(describeLearned(1200n, 20n, 200)).toBe(
      "It learned from 1,200 spam and 20 good messages that people moved into Junk or out of it, and uses that from 200 of each on.",
    );
    expect(describeLearned(200n, 200n, 200)).not.toContain("on.");
  });

  it("puts those first that are about to refuse mail", () => {
    const box = (address: string, usedBytes: bigint) =>
      create(MailboxSchema, { address, usedBytes, sizeBytes: 100n });
    const order = byFullness([box("c@x", 10n), box("b@x", 99n), box("a@x", 80n), box("d@x", 91n)]);
    expect(order.map((b) => b.address)).toEqual(["b@x", "d@x", "a@x", "c@x"]);
  });

  it("knows every kind of record", () => {
    const all = Object.values(MailRecordPurpose).filter((v) => typeof v === "number");
    for (const p of all) expect(recordPurposes[p as MailRecordPurpose].label).toBeTruthy();
    expect(
      all.filter((purpose) => isNeeded({ purpose: purpose as MailRecordPurpose })),
    ).toHaveLength(4);
  });
});
