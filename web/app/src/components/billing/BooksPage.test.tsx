// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  BillingSettingsService,
  BooksService,
  type ExportBooksRequest,
  ReadDistanceSalesResponseSchema,
  type ReadFiguresRequest,
  ReadFiguresResponseSchema,
  SaleKind,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { dayText } from "../../lib/billing.ts";
import { months, quarters, years } from "../../lib/books.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BooksPage } from "./BooksPage.tsx";

const today = Date.UTC(2027, 3, 1);

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

interface Calls {
  reads: ReadFiguresRequest[];
  exports: ExportBooksRequest[];
}

function server(calls: Calls, oneStop = false) {
  return createRouterTransport(({ service }) => {
    // Where the seller is, it is another day than here.
    service(BillingSettingsService, {
      readBillingSettings: () => ({ today: timestampFromMs(today) }),
    });
    service(BooksService, {
      readDistanceSales: () =>
        create(ReadDistanceSalesResponseSchema, {
          applies: true,
          limit: euro(1000000n),
          thisYear: euro(850000n),
          lastYear: euro(0n),
          oneStop,
          missing: ["UAH"],
        }),
      readFigures: (req) => {
        calls.reads.push(req);
        return create(ReadFiguresResponseSchema, {
          foreign: [
            { country: "FR", rate: 2000, net: euro(5800n), tax: euro(1160n) },
            { country: "ES", rate: 2100, net: euro(100n), tax: euro(21n), registered: true },
          ],
          corrections: [
            {
              country: "FR",
              rate: 2000,
              net: euro(-5000n),
              tax: euro(-1000n),
              corrects: timestampFromMs(Date.UTC(2027, 0, 1)),
            },
          ],
          firms: [{ taxNumber: "FR40303265045", name: "Boulangerie", net: euro(10000n) }],
          sales: [
            {
              tax: { kind: SaleKind.HOME, country: "DE", name: "VAT", rate: 1900 },
              net: euro(10000n),
              amount: euro(1900n),
              papers: 3,
            },
          ],
          preliminary: true,
        });
      },
      exportBooks: async function* (req) {
        calls.exports.push(req);
        yield { part: new Uint8Array(3) };
        yield { part: new Uint8Array(4) };
      },
    });
  });
}

describe("BooksPage", () => {
  it("shows how near the limit is, and the figures of the last quarter", async () => {
    const calls: Calls = { reads: [], exports: [] };
    const { container } = renderWithApi(<BooksPage />, server(calls));
    expect(await screen.findByRole("meter", { name: /Of the limit/ })).toBeVisible();
    expect(screen.getByText(/is known for UAH/)).toBeVisible();
    const shop = within(await screen.findByRole("table", { name: "For the One-Stop-Shop" }));
    expect(shop.getByText("France")).toBeVisible();
    expect(shop.getByText("€11.60")).toBeVisible();
    expect(shop.queryByText("Spain")).toBeNull();
    expect(
      within(screen.getByRole("table", { name: "Registered yourself" })).getByText("Spain"),
    ).toBeVisible();
    expect(
      within(screen.getByRole("table", { name: "Corrections" })).getByText("-€10.00"),
    ).toBeVisible();
    expect(screen.getByText("FR40303265045")).toBeVisible();
    expect(screen.getByText(/These figures are not final/)).toBeVisible();
    await expectAccessible(container);
    const first = calls.reads[0]?.first;
    expect(first && dayText(timestampDate(first))).toBe("2027-01-01");
    const time = within(screen.getAllByLabelText<HTMLSelectElement>("Time")[0] as HTMLElement);
    expect(time.getAllByRole("option")[0]).toHaveTextContent("Quarter 2 of 2027");
  });

  it("says when consumers pay the tax of their own country already", async () => {
    renderWithApi(<BooksPage />, server({ reads: [], exports: [] }, true));
    expect(await screen.findByText(/They pay the VAT of their own country now/)).toBeVisible();
    expect(screen.queryByRole("meter")).toBeNull();
  });

  it("puts the parts of the archive together", async () => {
    const calls: Calls = { reads: [], exports: [] };
    const saved: Blob[] = [];
    URL.createObjectURL = vi.fn((b: Blob) => {
      saved.push(b);
      return "blob:x";
    }) as typeof URL.createObjectURL;
    URL.revokeObjectURL = vi.fn();
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    renderWithApi(<BooksPage />, server(calls));
    fireEvent.click(await screen.findByLabelText("With the papers of all bills"));
    fireEvent.click(screen.getByRole("button", { name: "Download" }));
    await waitFor(() => expect(saved[0]).toMatchObject({ type: "application/zip", size: 7 }));
    expect(calls.exports[0]?.papers).toBe(false);
    click.mockRestore();
  });
});

describe("times", () => {
  const days = (all: { first: Date; last: Date }[]) =>
    all.map((s) => `${dayText(s.first)} ${dayText(s.last)}`);

  it("goes back over the turn of the year", () => {
    const today = new Date("2027-02-10T00:00:00Z");
    expect(days(quarters(today, 3))).toEqual([
      "2027-01-01 2027-03-31",
      "2026-10-01 2026-12-31",
      "2026-07-01 2026-09-30",
    ]);
    expect(quarters(today, 2).map((q) => q.label)).toEqual([
      "Quarter 1 of 2027",
      "Quarter 4 of 2026",
    ]);
    expect(days(months(today, 3))).toEqual([
      "2027-02-01 2027-02-28",
      "2027-01-01 2027-01-31",
      "2026-12-01 2026-12-31",
    ]);
    expect(days(years(today, 1))).toEqual(["2027-01-01 2027-12-31"]);
  });
});
