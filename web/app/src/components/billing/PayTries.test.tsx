// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { InvoiceDetailsSchema, InvoiceKind, InvoiceState, PayTryState } from "@innkeeper/api";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible } from "../test-utils.tsx";
import { PayTries, wayText } from "./PayTries.tsx";

const at = timestampFromMs(Date.UTC(2027, 0, 4, 10));
const amount = { units: 1190n, currency: "EUR", decimals: 2 };

type Fields = Omit<MessageInitShape<typeof InvoiceDetailsSchema>, "$typeName" | "$unknown">;

const bill = (more: Fields) =>
  create(InvoiceDetailsSchema, {
    invoice: {
      kind: InvoiceKind.INVOICE,
      state: InvoiceState.OPEN,
      owed: amount,
      reference: "RF40INV0001",
    },
    parties: { seller: { name: "Ada Hosting", bank: { number: "DE89370400440532013000" } } },
    ...more,
  });

describe("PayTries", () => {
  it("shows the link, and what was tried", async () => {
    const { container } = render(
      <PayTries
        details={bill({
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
        })}
      />,
    );
    expect(screen.getByRole("textbox", { name: "Link for paying" })).toHaveValue(
      "https://panel.example.com/pay/abc",
    );
    expect(screen.getByText(/Visa 9995/)).toBeInTheDocument();
    expect(screen.getByText(/insufficient funds/)).toBeInTheDocument();
    expect(screen.getByText("Not booked")).toBeInTheDocument();
    expect(screen.getByText("It is not over 11.90 EUR.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("is not there if nobody can pay online, and nobody tried", () => {
    const { container } = render(<PayTries details={bill({})} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("names a way to pay", () => {
    expect(wayText({ wayKind: "sepa_debit", wayBrand: "", wayLast4: "3000" })).toBe(
      "sepa debit 3000",
    );
    expect(wayText({ wayKind: "paypal", wayBrand: "", wayLast4: "" })).toBe("paypal");
    expect(wayText({ wayKind: "", wayBrand: "", wayLast4: "" })).toBe("");
  });
});
