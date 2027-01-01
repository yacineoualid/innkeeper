// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { type Timestamp, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AheadService,
  Behind,
  BuyerService,
  InvoiceKind,
  InvoiceSchema,
  InvoiceService,
  InvoiceState,
  MovementKind,
  OldBillsService,
  PaymentService,
  type ReadAheadResponseSchema,
  type Way,
  WaySchema,
  WayService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { saveFile } from "../../../lib/saveFile.ts";
import { expectAccessible, renderWithApi } from "../../test-utils.tsx";
import { CustomerBills } from "./CustomerBills.tsx";

vi.mock("../../../lib/saveFile.ts", () => ({ saveFile: vi.fn() }));

// Only the clock: what waits, waits as always.
beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-12-31T10:00:00Z") });
});
afterEach(() => {
  vi.useRealTimers();
});

const euro = (cents: number) => ({ units: BigInt(cents), currency: "EUR", decimals: 2 });
const on = (year: number, month: number, day: number): Timestamp =>
  timestampFromMs(Date.UTC(year, month - 1, day));

const bill = (
  n: number,
  day: Timestamp,
  more: Omit<MessageInitShape<typeof InvoiceSchema>, "$typeName" | "$unknown"> = {},
) =>
  create(InvoiceSchema, {
    id: `i${n}`,
    kind: InvoiceKind.INVOICE,
    state: InvoiceState.SETTLED,
    number: `INV-${n}`,
    issuedOn: day,
    gross: euro(1200),
    owed: euro(0),
    customerId: "c1",
    what: ["Medium (tulips)"],
    lines: 1,
    ...more,
  });

const visa = (month: number, year: number) =>
  create(WaySchema, {
    kind: "card",
    brand: "visa",
    last4: "4242",
    endsMonth: month,
    endsYear: year,
  });

function server({
  invoices = [bill(1, on(2026, 12, 14))],
  ahead = {},
  way,
  owed = 0,
}: {
  invoices?: ReturnType<typeof bill>[];
  ahead?: MessageInitShape<typeof ReadAheadResponseSchema>;
  way?: Way;
  owed?: number;
}) {
  const calls: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(InvoiceService, {
      listInvoices: () => ({ invoices }),
      readPaper: (r) => {
        calls.push(`paper ${r.invoiceId}`);
        return {
          paper: { name: "INV-1.pdf", type: "application/pdf", content: new Uint8Array(3) },
        };
      },
    });
    service(PaymentService, {
      readAccount: () => ({
        balances: [{ owed: euro(owed), overdue: euro(0), credit: euro(300) }],
        movements: [
          { id: "m1", kind: MovementKind.RECEIVED, at: on(2026, 12, 14), amount: euro(-1200) },
        ],
      }),
    });
    service(AheadService, { readAhead: () => ahead });
    service(WayService, {
      readWay: () => ({ way, offered: true, automatic: true }),
      addWay: () => {
        calls.push("add");
        // jsdom goes nowhere, and an address within the page is no way to another one.
        return { url: "#another-card" };
      },
    });
    service(BuyerService, {
      readBuyer: () => ({ buyer: { name: "Annas Tulips", address: { city: "Berlin" } } }),
    });
    service(OldBillsService, { listOldBills: () => ({}) });
  });
  return { transport, calls };
}

const show = (s: ReturnType<typeof server>, canManage = true) =>
  renderWithApi(
    <CustomerBills
      customerId="c1"
      canManage={canManage}
      head={(says) => (
        <>
          <h1>Bills</h1>
          <p>{says}</p>
        </>
      )}
    />,
    s.transport,
  );

const next = {
  billOn: on(2027, 1, 1),
  dueOn: on(2027, 1, 14),
  lines: [{ description: "Medium (tulips)", from: on(2027, 1, 14), to: on(2027, 2, 13) }],
  gross: euro(1200),
  taken: true,
};

it("shows a year of bills, what each was for, and its paper", async () => {
  const s = server({
    invoices: [
      bill(3, on(2026, 12, 14)),
      bill(2, on(2026, 3, 14), {
        what: ["Medium (tulips)", "The domain tulips.example"],
        lines: 2,
        gross: euro(2690),
      }),
      bill(4, on(2026, 3, 1), {
        kind: InvoiceKind.CREDIT_NOTE,
        gross: euro(500),
        correctsNumber: "INV-1",
      }),
      bill(1, on(2025, 11, 14)),
    ],
  });
  const { container } = show(s);
  expect(await screen.findByRole("heading", { name: "2026: €33.90" })).toBeVisible();
  const list = screen.getByRole("list", { name: "Bills of 2026" });
  const [first, second, third] = within(list).getAllByRole("listitem");
  expect(first).toHaveTextContent(/14: Bill INV-3.*Medium \(tulips\) Paid €12\.00$/);
  expect(second).toHaveTextContent("Medium (tulips) and the domain tulips.example");
  expect(third).toHaveTextContent("Takes back a part of INV-1 -€5.00");
  await expectAccessible(container);
  fireEvent.click(within(list).getByRole("button", { name: "Download Bill INV-3" }));
  await waitFor(() => expect(saveFile).toHaveBeenCalledOnce());
  expect(s.calls).toEqual(["paper i3"]);
  fireEvent.click(screen.getByRole("radio", { name: "2025" }));
  expect(screen.getByRole("list", { name: "Bills of 2025" })).toHaveTextContent("INV-1");
  expect(screen.getByText("You have €3.00 of credit.")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: /^All that moved/ }));
  expect(screen.getByRole("list", { name: "All that moved" })).toHaveTextContent("Payment");
});

it("says which bill comes next, and what comes after it", async () => {
  show(
    server({
      ahead: {
        bills: [
          next,
          {
            billOn: on(2027, 3, 1),
            dueOn: on(2027, 3, 14),
            lines: [{ description: "The domain tulips.example" }],
            gross: euro(1490),
          },
        ],
      },
    }),
  );
  expect(await screen.findByRole("heading", { name: "The next one" })).toBeVisible();
  expect(
    screen.getByText(
      /^For Medium \(tulips\), from .*14 to .*13\. It comes on .*1, and is taken on .*14\.$/,
    ),
  ).toBeVisible();
  expect(screen.getByRole("list", { name: "Those after it" })).toHaveTextContent(
    /€14\.90 for the domain tulips\.example/,
  );
});

it("says of a late bill what follows on which day", async () => {
  const { container } = show(
    server({
      owed: 1200,
      way: visa(3, 2030),
      invoices: [bill(1, on(2026, 12, 1), { state: InvoiceState.OVERDUE, owed: euro(1200) })],
      ahead: {
        bills: [next],
        late: [
          {
            invoiceId: "i1",
            number: "INV-1",
            owed: euro(1200),
            dueOn: on(2026, 12, 14),
            refused: true,
            tryOn: on(2027, 1, 4),
            projects: ["tulips"],
            stopsOn: on(2027, 1, 11),
            endsOn: on(2027, 2, 25),
          },
        ],
      },
    }),
  );
  const lamp = await screen.findByRole("region", { name: "Needs you: bill INV-1" });
  expect(lamp).toHaveTextContent(/^€12\.00 should have been paid by .*14/);
  expect(lamp).toHaveTextContent(
    /Your bank did not let us take it from your Visa card ending in 4242\. We try once more on .*4\./,
  );
  expect(
    within(lamp)
      .getAllByRole("definition")
      .map((d) => d.textContent),
  ).toEqual([
    "We try to take it once more, and write to you",
    "tulips stands still. Visitors see that, and nothing is deleted",
    "It ends. Until then, one payment brings all of it back",
  ]);
  expect(within(lamp).getByRole("link", { name: "Pay it now: bill INV-1" })).toHaveAttribute(
    "href",
    "/panel/bills/c1/i1",
  );
  expect(screen.getByText(/^You owe €12\.00\. You have €3\.00 of credit\.$/)).toBeVisible();
  expect(screen.getByRole("list", { name: "Bills of 2026" })).toHaveTextContent("Late");
  await expectAccessible(container);
});

it("threatens nobody whose money is on its way", async () => {
  show(
    server({
      ahead: {
        late: [
          {
            invoiceId: "i1",
            number: "INV-1",
            owed: euro(1200),
            waits: Behind.MOVING,
            stopsOn: on(2027, 1, 11),
          },
        ],
      },
    }),
  );
  const lamp = await screen.findByRole("region", { name: "Needs you: bill INV-1" });
  expect(lamp).toHaveTextContent("Your payment is on its way.");
  expect(within(lamp).queryByText("If nothing comes")).toBeNull();
});

it("asks for another card before the next bill needs it", async () => {
  const s = server({ way: visa(12, 2026), ahead: { bills: [next] } });
  show(s);
  const lamp = await screen.findByRole("region", { name: "Needs you: your card" });
  expect(lamp).toHaveTextContent("Your Visa card ending in 4242 runs out this month");
  fireEvent.click(within(lamp).getByRole("button", { name: "Give another card" }));
  await waitFor(() => expect(s.calls).toEqual(["add"]));
});

it("asks for none that is good for the next bill, nor those who may not change it", async () => {
  const good = show(server({ way: visa(1, 2027), ahead: { bills: [next] } }));
  await screen.findByRole("heading", { name: "The next one" });
  expect(screen.queryByRole("region", { name: "Needs you: your card" })).toBeNull();
  good.unmount();
  show(server({ way: visa(12, 2026), ahead: { bills: [next] } }), false);
  await screen.findByRole("heading", { name: "The next one" });
  expect(screen.queryByRole("region", { name: "Needs you: your card" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Change…" })).toBeNull();
});

it("says when the first bill comes", async () => {
  show(server({ invoices: [], ahead: { bills: [next] } }));
  expect(await screen.findByText(/^There are none yet\. The first comes on .*1\.$/)).toBeVisible();
});
