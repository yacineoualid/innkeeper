// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import {
  looksLikeVatNumber,
  type Order,
  parseDomainQuery,
  searchDomains,
  suggestDomains,
  summarise,
  vatFor,
  vatOn,
} from "./checkout.ts";

const base: Order = {
  plan: "pro",
  period: "month",
  domain: null,
  addOns: [],
  country: "FR",
  business: false,
  vatNumber: "",
  coupon: "",
};

describe("parseDomainQuery", () => {
  it.each([
    ["bakery", { label: "bakery" }],
    ["Bakery.EU", { label: "bakery", tld: "eu" }],
    ["https://www.bakery.com/menu?x=1", { label: "bakery", tld: "com" }],
    ["  my-bakery  ", { label: "my-bakery" }],
    ["bakery.co.uk", null],
    ["-bakery", null],
    ["bakery-", null],
    ["bak ery", null],
    ["", null],
  ])("%j", (query, want) => {
    expect(parseDomainQuery(query)).toEqual(want);
  });
});

describe("searchDomains", () => {
  it("puts the typed extension first and gives the same answer each time", () => {
    const results = searchDomains("harbour.dev");
    expect(results?.map((r) => r.name)).toEqual([
      "harbour.dev",
      "harbour.com",
      "harbour.eu",
      "harbour.net",
    ]);
    expect(searchDomains("harbour.dev")).toEqual(results);
  });

  it("shows well-known names as taken", () => {
    expect(searchDomains("google")?.every((r) => !r.available)).toBe(true);
  });

  it("finds some names free and some taken", () => {
    const all = ["harbour", "lumen", "kettle", "maple", "cobalt"].flatMap(
      (name) => searchDomains(name) ?? [],
    );
    expect(all.some((r) => r.available)).toBe(true);
    expect(all.some((r) => !r.available)).toBe(true);
  });

  it("refuses what cannot be a name", () => {
    expect(searchDomains("not a domain")).toBeNull();
  });
});

describe("suggestDomains", () => {
  it("offers free names close to a taken one", () => {
    const ideas = suggestDomains("google");
    expect(ideas).toHaveLength(3);
    for (const idea of ideas) {
      expect(idea.available).toBe(true);
      expect(idea.name).toMatch(/google.*\.(com|eu)$/);
    }
  });
});

describe("looksLikeVatNumber", () => {
  it.each([
    ["DE", "DE123456789", true],
    ["DE", "de 123 456 789", true],
    ["FR", "FR12345678901", true],
    ["CH", "CHE-123.456.789", true],
    ["DE", "FR123456789", false],
    ["DE", "DE1234", false],
    ["US", "US123456789", false],
  ])("%s %s", (country, number, want) => {
    expect(looksLikeVatNumber(country, number)).toBe(want);
  });
});

describe("vatFor", () => {
  it.each([
    ["a person in Germany pays German VAT", "DE", false, "", "standard", 1900],
    ["a person in the host's country pays its VAT", "FR", false, "", "standard", 2000],
    ["a business abroad with a VAT number pays none", "DE", true, "DE123456789", "reverse", 0],
    ["a business abroad without a valid number pays VAT", "DE", true, "DE12", "standard", 1900],
    ["a business in the host's country pays VAT", "FR", true, "FR12345678901", "standard", 2000],
    ["a buyer in a country without VAT pays none", "US", false, "", "none", 0],
    ["Swiss VAT has a fractional rate", "CH", false, "", "standard", 810],
  ])("%s", (_, country, business, number, kind, rateBp) => {
    const vat = vatFor(country, business, number);
    expect(vat.kind).toBe(kind);
    expect(vat.rateBp).toBe(rateBp);
  });

  it("names the country and the rate", () => {
    expect(vatFor("CH", false, "").label).toBe("VAT (Switzerland, 8.1%)");
  });
});

describe("vatOn", () => {
  it("rounds to the nearest cent", () => {
    expect(vatOn(1299, 2000)).toBe(260); // 259.8
    expect(vatOn(1299, 810)).toBe(105); // 105.219
    expect(vatOn(0, 2000)).toBe(0);
  });
});

describe("summarise", () => {
  it("prices a monthly plan with VAT", () => {
    const s = summarise(base);
    expect(s.lines).toEqual([{ label: "Pro hosting", detail: "monthly", cents: 900 }]);
    expect(s.vat.cents).toBe(180);
    expect(s.totalCents).toBe(1080);
    expect(s.renewalCents).toBe(1080);
  });

  it("charges ten months for a year, add-ons too", () => {
    const s = summarise({ ...base, period: "year", addOns: ["backups"] });
    expect(s.lines.map((l) => l.cents)).toEqual([9000, 3000]);
    expect(s.subtotalCents).toBe(12000);
  });

  it("does not charge for an add-on the plan includes", () => {
    const s = summarise({ ...base, plan: "business", addOns: ["priority", "ip"] });
    expect(s.lines.map((l) => l.label)).toEqual(["Business hosting", "Dedicated IPv4 address"]);
  });

  it("adds the domain's first year, which does not renew with the plan", () => {
    const domain = { name: "harbour.eu", yearlyCents: 799, available: true };
    const s = summarise({ ...base, domain });
    expect(s.subtotalCents).toBe(1699);
    expect(s.renewalCents).toBe(1080);
  });

  it("takes a coupon off the plan and add-ons but not the domain", () => {
    const domain = { name: "harbour.eu", yearlyCents: 799, available: true };
    const s = summarise({ ...base, addOns: ["backups"], domain, coupon: "welcome10" });
    expect(s.lines.at(-1)).toEqual({
      label: "Coupon WELCOME10",
      detail: "10% off the first period",
      cents: -120,
    });
    expect(s.subtotalCents).toBe(900 + 300 + 799 - 120);
    expect(s.renewalCents).toBe(1440);
  });

  it("ignores an unknown coupon", () => {
    expect(summarise({ ...base, coupon: "NOPE" }).lines).toHaveLength(1);
  });

  it("leaves VAT out under the reverse charge", () => {
    const s = summarise({ ...base, country: "DE", business: true, vatNumber: "DE123456789" });
    expect(s.vat.kind).toBe("reverse");
    expect(s.totalCents).toBe(900);
  });
});
