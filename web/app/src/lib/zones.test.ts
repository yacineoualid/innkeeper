// SPDX-License-Identifier: AGPL-3.0-only

import { ZoneState, ZoneUse } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  changeOf,
  cleanName,
  emptyFields,
  fullName,
  missingIn,
  newRow,
  put,
  readData,
  recordTypes,
  rowsOf,
  shownData,
  templates,
  ttlChoices,
  ttlLabel,
  writeData,
  type ZoneRecord,
  zoneRefreshInterval,
} from "./zones.ts";

const record = (name: string, type: string, data: string, ttl = 3600): ZoneRecord => ({
  name,
  type,
  ttl,
  data,
});

describe("record forms", () => {
  it.each([
    ["A", "192.0.2.10", { address: "192.0.2.10" }],
    ["CNAME", "shop.example.net", { target: "shop.example.net" }],
    ["MX", "10 mail.example.com", { priority: "10", target: "mail.example.com" }],
    ["TXT", 'v=spf1 mx  -all "x"', { text: 'v=spf1 mx  -all "x"' }],
    [
      "SRV",
      "0 5 443 sip.example.com",
      { priority: "0", weight: "5", port: "443", target: "sip.example.com" },
    ],
    [
      "CAA",
      '0 issue "letsencrypt.org; validationmethods=dns-01"',
      { flags: "0", tag: "issue", value: "letsencrypt.org; validationmethods=dns-01" },
    ],
    ["TLSA", "3 1 1 abab", { usage: "3", selector: "1", matching: "1", hash: "abab" }],
    ["SSHFP", "4 2 abab", { algorithm: "4", kind: "2", hash: "abab" }],
    [
      "HTTPS",
      '1 . alpn="h2,h3" port="8443"',
      { priority: "1", target: ".", settings: 'alpn="h2,h3" port="8443"' },
    ],
  ])("reads and writes %s", (type, data, fields) => {
    expect(readData(type, data)).toEqual(fields);
    expect(writeData(type, fields)).toBe(data);
  });

  it("leaves out the dot at the end of names", () => {
    expect(readData("MX", "10 mail.example.com.").target).toBe("mail.example.com");
    expect(readData("MX", "0 .").target).toBe(".");
    expect(shownData(record("@", "MX", "10 mail.example.com."))).toBe("10 mail.example.com");
    expect(shownData(record("@", "MX", "0 ."))).toBe("0 .");
    expect(shownData(record("@", "TXT", "The end."))).toBe("The end.");
  });

  it("has a form for each type, with what is usual filled in", () => {
    expect(recordTypes.map((t) => t.type).sort()).toEqual([
      "A",
      "AAAA",
      "CAA",
      "CNAME",
      "HTTPS",
      "MX",
      "NS",
      "SRV",
      "SSHFP",
      "SVCB",
      "TLSA",
      "TXT",
    ]);
    expect(emptyFields("MX")).toEqual({ priority: "10", target: "" });
  });
});

describe("names", () => {
  it.each([
    ["", "@"],
    ["@", "@"],
    ["example.com", "@"],
    ["WWW", "www"],
    ["www.example.com", "www"],
    ["www.example.com.", "www"],
    ["a.b", "a.b"],
    ["myexample.com", "myexample.com"],
  ])("takes %j for %s", (typed, kept) => {
    expect(cleanName("example.com", typed)).toBe(kept);
  });

  it("writes whole names", () => {
    expect(fullName("example.com", "@")).toBe("example.com");
    expect(fullName("example.com", "*.shop")).toBe("*.shop.example.com");
  });
});

it("says how long a record is remembered", () => {
  expect([60, 3600, 7200, 90_000, 172_800, 61].map(ttlLabel)).toEqual([
    "1 minute",
    "1 hour",
    "2 hours",
    "25 hours",
    "2 days",
    "61 seconds",
  ]);
  expect(ttlChoices(7200).map((c) => c.value)).toEqual([
    60, 300, 900, 3600, 7200, 14_400, 86_400, 604_800,
  ]);
  expect(ttlChoices(300)).toHaveLength(7);
});

describe("changes", () => {
  it("collects them", () => {
    const [a, b] = rowsOf([record("@", "A", "192.0.2.1"), record("www", "A", "192.0.2.1")]);
    if (!a || !b) throw new Error("no rows");
    expect(changeOf(a)).toBeUndefined();
    expect(changeOf({ ...a, record: { ...a.record, ttl: 60 } })).toBe("changed");
    expect(changeOf({ ...b, removed: true })).toBe("removed");
    expect(changeOf(newRow(record("x", "A", "192.0.2.1")))).toBe("new");
  });

  it("puts records in place of others, and leaves what is there already", () => {
    const rows = [
      ...rowsOf([
        record("@", "MX", "10 old.example."),
        record("@", "MX", "1 smtp.google.com.", 300),
        record("@", "TXT", "v=spf1 -all"),
        record("@", "TXT", "proof"),
      ]),
      newRow(record("@", "MX", "20 mine.example.")),
    ];
    const google = templates.find((t) => t.id === "google");
    if (!google) throw new Error("no template");
    const next = put(rows, google.records({}), google.replaces);
    expect(next.map((r) => [r.record.data, changeOf(r)])).toEqual([
      ["10 old.example.", "removed"],
      ["1 smtp.google.com.", undefined],
      ["v=spf1 -all", "removed"],
      ["proof", undefined],
      ["v=spf1 include:_spf.google.com ~all", "new"],
    ]);
  });

  it("compares versions", () => {
    const old = [record("@", "A", "192.0.2.1"), record("www", "A", "192.0.2.1")];
    const now = [record("@", "A", "192.0.2.1", 60)];
    expect(missingIn(now, old)).toEqual([old[1]]);
    expect(missingIn(old, now)).toEqual([]);
  });
});

describe("templates", () => {
  const use = (id: string, fields: Record<string, string>, before: ZoneRecord[]) => {
    const t = templates.find((x) => x.id === id);
    if (!t) throw new Error(`no template ${id}`);
    return put(rowsOf(before), t.records(fields), t.replaces)
      .filter((r) => !r.removed)
      .map((r) => `${r.record.name} ${r.record.type} ${r.record.data}`);
  };

  it("lets a domain send no mail, and have mail again", () => {
    const none = use("none", {}, [
      record("@", "A", "192.0.2.1"),
      record("@", "MX", "10 old.example."),
      record("k1._domainkey", "TXT", "v=DKIM1; p=AAAA"),
    ]);
    expect(none).toEqual([
      "@ A 192.0.2.1",
      "@ MX 0 .",
      "@ TXT v=spf1 -all",
      "_dmarc TXT v=DMARC1; p=reject; adkim=s; aspf=s",
      "*._domainkey TXT v=DKIM1; p=",
    ]);
    const again = use(
      "google",
      { dkim: " v=DKIM1; k=rsa; p=BBBB " },
      none.map((l) => {
        const [name = "", type = "", ...data] = l.split(" ");
        return record(name, type, data.join(" "));
      }),
    );
    expect(again).toEqual([
      "@ A 192.0.2.1",
      "@ MX 1 smtp.google.com.",
      "@ TXT v=spf1 include:_spf.google.com ~all",
      "google._domainkey TXT v=DKIM1; k=rsa; p=BBBB",
    ]);
  });

  it("takes the MX name that Microsoft shows", () => {
    expect(use("microsoft", { mx: "Example-com.mail.protection.outlook.com" }, [])).toEqual([
      "@ MX 0 example-com.mail.protection.outlook.com.",
      "@ TXT v=spf1 include:spf.protection.outlook.com -all",
      "autodiscover CNAME autodiscover.outlook.com.",
    ]);
  });
});

it("asks again soon while something is under way", () => {
  const zone = (state: ZoneState, use: ZoneUse) => ({ state, use });
  expect(zoneRefreshInterval([])).toBe(false);
  expect(zoneRefreshInterval([zone(ZoneState.READY, ZoneUse.USED)])).toBe(60_000);
  expect(zoneRefreshInterval([zone(ZoneState.READY, ZoneUse.UNSPECIFIED)])).toBe(15_000);
  expect(zoneRefreshInterval([zone(ZoneState.APPLYING, ZoneUse.USED)])).toBe(2000);
});
