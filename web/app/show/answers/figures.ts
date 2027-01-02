// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  BooksService,
  SaleKind,
  TaxService,
  TaxStatus,
  TermsRole,
  TermsService,
  type TryTaxRequest,
} from "@innkeeper/api";
import { ago, day, euro } from "../house.ts";
import { type Made, made } from "../transport.ts";

const rates: Record<string, number> = {
  AT: 2000,
  CH: 810,
  DE: 1900,
  ES: 2100,
  FR: 2000,
  GB: 2000,
  IT: 2200,
  NL: 2100,
  PL: 2300,
  SE: 2500,
};

/** What a made-up sale comes to: in the EU by the rate of the buyer's country, and elsewhere with none. */
function sale(r: TryTaxRequest) {
  const units = Number(r.amount?.units ?? 0n);
  const reverse = r.firm && r.country !== "DE";
  const rate = reverse ? 0 : (rates[r.country] ?? 0);
  const net = r.taxIncluded ? Math.round(units / (1 + rate / 10_000)) : units;
  const gross = r.taxIncluded && rate > 0 ? units : Math.round(net * (1 + rate / 10_000));
  return {
    tax: {
      kind:
        r.country === "DE"
          ? SaleKind.HOME
          : reverse
            ? SaleKind.REVERSE
            : rate > 0
              ? SaleKind.ABROAD
              : SaleKind.OUTSIDE,
      country: r.country,
      name: "VAT",
      rate,
    },
    amount: { net: euro(net), tax: euro(gross - net), gross: euro(gross) },
  };
}

/** What the host said to the tax office, what it wants to know, and the host's own texts. */
export function figures(): Made[] {
  let settings = {
    status: TaxStatus.REGISTERED,
    oneStop: true,
    elsewhere: ["CH"],
    note: "",
    updatedAt: ago(400 * day),
  };
  return [
    made(TaxService, {
      readTaxes: () => ({
        settings,
        country: "DE",
        inEu: true,
        usualNote: "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
        rates: [
          {
            id: "r1",
            country: "LI",
            name: "MWST",
            rate: 810,
            firms: true,
            holdsFrom: ago(300 * day),
          },
        ],
        known: Object.entries(rates).map(([country, rate]) => ({
          country,
          name: "VAT",
          rate,
          firms: true,
          holdsFrom: ago(900 * day),
        })),
      }),
      saveTaxes: (r) => {
        if (r.settings) {
          const { status, oneStop, elsewhere, note } = r.settings;
          settings = { status, oneStop, elsewhere, note, updatedAt: ago(0) };
        }
        return { settings };
      },
      tryTax: sale,
    }),
    made(BooksService, {
      readDistanceSales: () => ({
        applies: true,
        limit: euro(1_000_000),
        thisYear: euro(214_000),
        lastYear: euro(1_842_000),
        oneStop: true,
      }),
      readFigures: (r) => ({
        foreign: [
          { country: "FR", rate: 2000, net: euro(84_000), tax: euro(16_800) },
          { country: "AT", rate: 2000, net: euro(62_500), tax: euro(12_500) },
          { country: "CH", rate: 810, net: euro(31_000), tax: euro(2511), registered: true },
        ],
        firms: [
          { taxNumber: "FR40303265045", name: "Maison Claire SARL", net: euro(54_000) },
          { taxNumber: "ATU12345675", name: "Studio Wien GmbH", net: euro(18_900) },
        ],
        sales: [
          {
            tax: { kind: SaleKind.HOME, country: "DE", name: "VAT", rate: 1900 },
            net: euro(1_312_000),
            amount: euro(249_280),
            papers: 561,
          },
          {
            tax: { kind: SaleKind.ABROAD, country: "FR", name: "VAT", rate: 2000 },
            net: euro(84_000),
            amount: euro(16_800),
            papers: 38,
          },
        ],
        preliminary: !!r.last && timestampDate(r.last).getTime() > Date.now(),
      }),
    }),
    made(TermsService, {
      listTerms: () => ({
        language: "en",
        customers: 214,
        terms: [
          {
            id: "t1",
            name: "Terms of service",
            role: TermsRole.TERMS,
            versions: [
              {
                id: "t1v2",
                number: 2,
                holdsFrom: ago(120 * day),
                asks: true,
                agreed: 198,
                createdBy: "Jonas Falk",
                language: "en",
                languages: ["de"],
              },
              {
                id: "t1v1",
                number: 1,
                holdsFrom: ago(1200 * day),
                asks: true,
                agreed: 187,
                createdBy: "Jonas Falk",
                language: "en",
              },
            ],
          },
          {
            id: "t2",
            name: "Privacy notice",
            role: TermsRole.PRIVACY,
            versions: [
              {
                id: "t2v1",
                number: 1,
                holdsFrom: ago(1200 * day),
                createdBy: "Jonas Falk",
                language: "en",
                languages: ["de"],
              },
            ],
          },
        ],
      }),
    }),
  ];
}
