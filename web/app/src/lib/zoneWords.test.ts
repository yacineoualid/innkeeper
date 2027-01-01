// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { SiteElsewhereSchema, SiteRecordSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { rowsOf, type ZoneRecord } from "./zones.ts";
import { inWordsOf, providerOf, sendersOf } from "./zoneWords.ts";

const r = (name: string, type: string, data: string): ZoneRecord => ({ name, type, data, ttl: 60 });

const words = (
  own: ZoneRecord[],
  more: { sites?: [string, string][]; mail?: ZoneRecord[]; elsewhere?: [string, string][] } = {},
) =>
  inWordsOf("tulips.example", {
    rows: rowsOf(own),
    siteRecords: (more.sites ?? []).flatMap(([name, site]) =>
      ["A", "AAAA"].map((type) =>
        create(SiteRecordSchema, { record: { name, type, data: "x" }, site, project: "tulips" }),
      ),
    ),
    mailRecords: more.mail ?? [],
    elsewhere: (more.elsewhere ?? []).map(([name, site]) =>
      create(SiteElsewhereSchema, { name, site }),
    ),
  }).map((g) => [g.name, ...g.lines.map((l) => `${l.what} → ${l.leads}`)]);

describe("a domain in words", () => {
  it("says which site is under which name, once", () => {
    expect(
      words([], {
        sites: [
          ["@", "shop"],
          ["www", "shop"],
          ["other", ""],
        ],
      }),
    ).toEqual([
      [
        "Websites",
        "tulips.example → shop",
        "www.tulips.example → shop",
        "other.tulips.example → A site of somebody else",
      ],
    ]);
  });

  it("says where its mail goes, and who sends for it", () => {
    const here = [
      r("@", "MX", "10 mail.host.example."),
      r("webmail", "CNAME", "mail.host.example."),
      r("ik1._domainkey", "TXT", "v=DKIM1; p=MIIB"),
      r("_dmarc", "TXT", "v=DMARC1; p=reject; rua=mailto:x@tulips.example"),
      r("_imaps._tcp", "SRV", "0 1 993 mail.host.example."),
    ];
    const spf = r("@", "TXT", "v=spf1 a:mail.host.example include:servers.mcsv.net -all");
    expect(words([spf], { mail: here })).toEqual([
      [
        "Mail",
        "Mail to @tulips.example → Your mailboxes here",
        "webmail.tulips.example → Reading mail in the browser",
        "Your signature → Others see by it that a message is from you",
        "Fakes in your name → Others are asked to refuse them",
        "Who may send in the name of the domain → This server and Mailchimp",
      ],
    ]);
    // With another provider, however many servers it has.
    expect(
      words([
        r("@", "MX", "1 aspmx.l.google.com."),
        r("@", "MX", "5 alt1.aspmx.l.google.com."),
        r("@", "TXT", "v=spf1 include:_spf.google.com ~all"),
        r("google._domainkey", "TXT", "v=DKIM1; p=x"),
      ])[0],
    ).toEqual([
      "Mail",
      "Mail to @tulips.example → Google",
      "Who may send in the name of the domain → Google",
      "A signature, google → Others see by it who has sent a message",
    ]);
    expect(words([r("@", "MX", "0 ."), r("@", "TXT", "v=spf1 -all")])[0]).toEqual([
      "Mail",
      "Mail to @tulips.example → Nobody: it takes no mail",
      "Who may send in the name of the domain → Nobody",
    ]);
  });

  it("says what somebody has added, and which site waits for a name", () => {
    expect(
      words(
        [
          r("till", "A", "203.0.113.80"),
          r("news", "CNAME", "pages.github.io."),
          r("docs", "CNAME", "www.tulips.example."),
          r("@", "TXT", "google-site-verification=6hQ"),
          r("@", "CAA", '0 issue "letsencrypt.org"'),
          r("lab", "NS", "ns1.far.example."),
          r("x", "TXT", "hello"),
        ],
        { elsewhere: [["till", "shop"]] },
      ),
    ).toEqual([
      [
        "Yours",
        "till.tulips.example → Another server, 203.0.113.80",
        "news.tulips.example → GitHub, pages.github.io",
        "docs.tulips.example → The same as www.tulips.example",
        "A proof for Google → google-site-verification=6hQ",
        'Who may issue certificates → Certificates: issue "letsencrypt.org"',
        "lab.tulips.example → Its DNS is at ns1.far.example",
        "A text at x.tulips.example → hello",
      ],
    ]);
    const [group] = inWordsOf("tulips.example", {
      rows: rowsOf([r("till", "A", "203.0.113.80"), r("old", "A", "203.0.113.81")]).map((x, i) =>
        i === 1 ? { ...x, removed: true } : x,
      ),
      siteRecords: [],
      mailRecords: [],
      elsewhere: [create(SiteElsewhereSchema, { name: "till", site: "shop" })],
    });
    expect(group?.lines).toMatchObject([{ waits: "shop", row: { record: { name: "till" } } }]);
  });

  it("knows whose servers these are", () => {
    expect(providerOf("tulips-example.mail.protection.outlook.com.")).toBe("Microsoft");
    expect(providerOf("mx.evilgoogle.com")).toBe("mx.evilgoogle.com");
    expect(sendersOf("v=spf1 mx a ip4:203.0.113.0/24 ?include:x.example -all", [])).toBe(
      "Whoever takes its mail, the server of its site, 203.0.113.0/24 and x.example",
    );
    expect(sendersOf("v=spf1 include:sendgrid.net include:u1.wl.sendgrid.net ~all", [])).toBe(
      "SendGrid",
    );
  });
});
