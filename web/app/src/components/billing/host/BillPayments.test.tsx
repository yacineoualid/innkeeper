// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  InvoiceDetailsSchema,
  InvoiceKind,
  InvoiceState,
  MovementKind,
  PaymentService,
  PayTryState,
} from "@innkeeper/api";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../../test-utils.tsx";
import { BillPayments, wayText } from "./BillPayments.tsx";

const at = timestampFromMs(Date.UTC(2027, 0, 4, 10));
const amount = { units: 1190n, currency: "EUR", decimals: 2 };

type Fields = Omit<MessageInitShape<typeof InvoiceDetailsSchema>, "$typeName" | "$unknown">;

const bill = (more: Fields) =>
  create(InvoiceDetailsSchema, {
    invoice: {
      id: "i1",
      number: "INV-1",
      kind: InvoiceKind.INVOICE,
      state: InvoiceState.OPEN,
      gross: amount,
      owed: amount,
      reference: "RF40INV0001",
    },
    parties: { seller: { name: "Ada Hosting", bank: { number: "DE89370400440532013000" } } },
    ...more,
  });

const moved = (units: bigint) => ({ ...amount, units });
const transport = createRouterTransport(({ service }) => {
  service(PaymentService, {
    readAccount: () => ({
      movements: [
        { id: "m1", kind: MovementKind.RECEIVED, at, amount: moved(-500n), invoiceId: "i1" },
        { id: "m2", kind: MovementKind.RECEIVED, at, amount: moved(-900n), invoiceId: "i2" },
        { id: "m3", kind: MovementKind.ISSUED, at, amount: moved(1190n), invoiceId: "i1" },
      ],
    }),
  });
});
const show = (more: Fields, customerId = "gone") =>
  renderWithApi(<BillPayments customerId={customerId} details={bill(more)} />, transport);

describe("BillPayments", () => {
  it("shows the link, and what was tried", async () => {
    const { container } = show({
      payUrl: "https://panel.example.com/pay/abc",
      tries: [
        {
          state: PayTryState.OPEN,
          amount,
          at,
          wayKind: "card",
          wayBrand: "visa",
          wayLast4: "9995",
          refusal: "Your card has insufficient funds.",
          refusedAt: at,
          paymentId: "pi_2",
        },
        {
          state: PayTryState.ODD,
          amount,
          at,
          problem: "it is not over 11.90 EUR",
          paymentId: "pi_1",
        },
      ],
    });
    expect(await screen.findByRole("textbox", { name: "Link for paying" })).toHaveValue(
      "https://panel.example.com/pay/abc",
    );
    expect(screen.getByText(/Visa 9995/)).toBeInTheDocument();
    expect(screen.getByText(/insufficient funds/)).toBeInTheDocument();
    expect(screen.getByText("Not booked")).toBeInTheDocument();
    expect(screen.getByText("It is not over 11.90 EUR.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("has what was paid of this bill, and of no other", async () => {
    show({}, "c1");
    const list = await screen.findByRole("list", { name: "What was paid" });
    expect(list.children).toHaveLength(1);
    expect(list).toHaveTextContent(/January 4.*: Payment-€5\.00$/);
  });

  it("says so if nothing came yet, and is not there for a credit note", async () => {
    const { unmount } = show({});
    expect(await screen.findByText("Nothing came yet.")).toBeVisible();
    unmount();
    show({ invoice: { id: "i1", number: "CN-1", kind: InvoiceKind.CREDIT_NOTE } });
    expect(screen.queryByText("Payments")).toBeNull();
  });

  it("names a way to pay", () => {
    expect(wayText({ wayKind: "sepa_debit", wayBrand: "", wayLast4: "3000" })).toBe(
      "sepa debit 3000",
    );
    expect(wayText({ wayKind: "paypal", wayBrand: "", wayLast4: "" })).toBe("paypal");
    expect(wayText({ wayKind: "", wayBrand: "", wayLast4: "" })).toBe("");
  });
});
