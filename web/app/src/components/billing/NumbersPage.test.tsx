// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type CurrencyNumbersSchema,
  LeavingWay,
  NumbersService,
  ReadNumbersResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { lateText, monthText, shareText } from "../../lib/numbers.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { NumbersPage } from "./NumbersPage.tsx";

const euro = (units: number) => ({ units: BigInt(units), currency: "EUR", decimals: 2 });
const month = (n: number) => timestampFromMs(Date.UTC(2026, n, 1));

/** The months of 2027 up to March, of which February is the first one that is known. */
const numbers = (changes = true): MessageInitShape<typeof CurrencyNumbersSchema> => ({
  currency: "EUR",
  monthly: euro(2567),
  customers: 2,
  ending: euro(900),
  unpaid: euro(0),
  months: Array.from({ length: 12 }, (_, i) => ({
    month: month(3 + i),
    ...(i >= 10 && { monthly: euro(i === 10 ? 3567 : 2567), customers: 13 - i }),
    ...(i === 10 &&
      changes && { change: { fromNew: euro(900), customersNew: 1, customersBefore: 2 } }),
    ...(i === 11 &&
      changes && {
        change: {
          fromNew: euro(0),
          fromBack: euro(0),
          fromMore: euro(200),
          fromLess: euro(0),
          fromLeft: euro(-1200),
          customersLeft: 1,
          customersBefore: 3,
        },
      }),
    billed: euro(i === 11 ? 5000 : 0),
    credited: euro(0),
    received: euro(i === 11 ? 5950 : 0),
    returned: euro(0),
    fees: euro(i === 11 ? 120 : 0),
  })),
  lost: [{ way: LeavingWay.UNPAID, customers: 1, monthly: euro(1200) }],
  products: [
    { productId: "p1", name: "Large", times: 1, monthly: euro(1667) },
    { productId: "p2", name: "Small", times: 1, monthly: euro(900) },
  ],
  owed: [
    { lateFrom: 0, bills: 2, customers: 1, owed: euro(2380) },
    { lateFrom: 91, bills: 1, customers: 1, owed: euro(1190) },
  ],
  toCome: Array.from({ length: 12 }, (_, i) => ({ month: month(14 + i), net: euro(1000 + i) })),
});

const show = (init: MessageInitShape<typeof ReadNumbersResponseSchema>) =>
  renderWithApi(
    <NumbersPage />,
    createRouterTransport(({ service }) =>
      service(NumbersService, { readNumbers: () => create(ReadNumbersResponseSchema, init) }),
    ),
  );

const rowsOf = (name: string) =>
  within(screen.getByRole("table", { name }))
    .getAllByRole("row")
    .map((r) =>
      [...r.querySelectorAll("th, td")].map((c) => c.textContent?.replace(/\s/g, " ")).join(" | "),
    );

describe("the numbers", () => {
  it("say what comes in, who left and what is open", async () => {
    const { container } = show({
      currencies: [numbers()],
      knownSince: month(13),
      undated: 1,
      words: [
        {
          at: timestampFromMs(Date.UTC(2027, 2, 9, 10)),
          customerId: "c1",
          customerName: "Annas Bakery",
          product: "Small",
          words: "Too much for one page.",
        },
        { at: timestampFromMs(Date.UTC(2027, 2, 8)), customerName: "A. Miller", words: "Bye." },
      ],
    });
    expect(await screen.findByText("What comes in again each month")).toBeVisible();
    expect(screen.getByText("Now").nextSibling).toHaveTextContent("€25.67");
    expect(screen.getByText("Of it ends soon").nextSibling).toHaveTextContent("€9.00");
    const slider = screen.getByRole("slider", { name: /^The last twelve months/ });
    fireEvent.focus(slider);
    expect(slider).toHaveAttribute("aria-valuetext", "March 2027: €25.67");
    fireEvent.change(slider, { target: { value: "9" } });
    expect(slider).toHaveAttribute("aria-valuetext", "January 2027: –");
    expect(rowsOf("What changed")).toEqual([
      "Month | New | Back again | Pay more | Pay less | Left | Customers",
      "March 2027 | – | – | €2.00 | – | -€12.00 (1) | 2",
      "February 2027 | €9.00 (1) | – | – | – | – | 3",
    ]);
    expect(screen.getByText("1 left, and 1 came. At the beginning there were 2.")).toBeVisible();
    expect(rowsOf("How they left")[1]).toBe("Did not pay | 1 | €12.00");
    expect(rowsOf("What each product brings").slice(1)).toEqual([
      "Large | 1 | €16.67 | 65%",
      "Small | 1 | €9.00 | 35%",
    ]);
    expect(rowsOf("What customers owe").slice(1)).toEqual([
      "Not due yet | 2 | 1 | €23.80",
      "More than 90 days late | 1 | 1 | €11.90",
    ]);
    const money = rowsOf("Billed, and come in");
    expect(money).toHaveLength(13);
    expect(money[1]).toBe("March 2027 | €50.00 | – | €59.50 | – | €1.20");
    expect(money[2]).toBe("February 2027 | – | – | – | – | –");
    expect(screen.getByRole("link", { name: "Enter the days" })).toHaveAttribute(
      "href",
      "/console/sales/renewals",
    );
    const words = within(screen.getByRole("list", { name: "What they wrote" }));
    expect(words.getByText("Too much for one page.")).toBeVisible();
    expect(words.getByRole("link", { name: "Annas Bakery" })).toHaveAttribute(
      "href",
      "/console/customers/c1",
    );
    expect(words.queryByRole("link", { name: "A. Miller" })).toBeNull();
    await expectAccessible(container);
  });

  it("have no changes before two months are known", async () => {
    show({ currencies: [numbers(false)] });
    expect(await screen.findByText(/^Innkeeper writes this down each night/)).toBeVisible();
    expect(screen.queryByText("What changed")).toBeNull();
    expect(screen.queryByText("Who left")).toBeNull();
    expect(screen.queryByRole("link", { name: "Enter the days" })).toBeNull();
  });

  it("are apart for each currency", async () => {
    show({
      currencies: [
        numbers(),
        { currency: "USD", monthly: { units: 700n, currency: "USD", decimals: 2 } },
      ],
    });
    const dollars = within(await screen.findByRole("region", { name: "In USD" }));
    expect(dollars.getByText("Now").nextSibling).toHaveTextContent("$7.00");
    expect(dollars.getByText("Every bill is paid.")).toBeVisible();
    expect(screen.getByRole("region", { name: "In EUR" })).toBeVisible();
  });

  it("say so if nobody bought anything", async () => {
    show({});
    expect(await screen.findByText(/^Nobody has bought anything yet/)).toBeVisible();
  });
});

describe("words for numbers", () => {
  it("say how late, which share and which month", () => {
    expect([0, 1, 31, 61, 91].map(lateText)).toEqual([
      "Not due yet",
      "1 to 30 days late",
      "31 to 60 days late",
      "61 to 90 days late",
      "More than 90 days late",
    ]);
    expect(shareText(1, 3)).toBe("33%");
    expect(shareText(1, 40)).toBe("2.5%");
    expect(shareText(0, 40)).toBe("0%");
    expect(shareText(1, 0)).toBe("–");
    // The month is that of UTC, wherever the reader is.
    expect(monthText(timestampFromMs(Date.UTC(2027, 0, 1)))).toBe("January 2027");
  });
});
