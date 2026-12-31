// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  InvoiceDetailsSchema,
  InvoiceKind,
  InvoiceState,
  type Way,
  WayResult,
  WaySchema,
  WayService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { stateOf } from "../../lib/billing.ts";
import { wayEnds, wayName } from "../../lib/ways.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { HowToPay } from "./HowToPay.tsx";
import { HowYouPay } from "./own/HowYouPay.tsx";
import { PaysWith } from "./PaysWith.tsx";

const at = timestampFromMs(Date.UTC(2027, 0, 4, 10));
const visa = create(WaySchema, {
  kind: "card",
  brand: "visa",
  last4: "4242",
  endsMonth: 3,
  endsYear: 2030,
  agreedAt: at,
});

function server(first?: Way, offered = true, result = WayResult.PAID) {
  let way = first;
  const calls = { removed: 0, added: 0, paid: [] as string[] };
  const transport = createRouterTransport(({ service }) =>
    service(WayService, {
      readWay: () => ({ way, offered, automatic: true }),
      addWay: () => {
        calls.added++;
        return { url: "https://panel.example.com/pay/abc" };
      },
      removeWay: () => {
        calls.removed++;
        way = undefined;
        return {};
      },
      payWithWay: (req) => {
        calls.paid.push(req.invoiceId);
        return { result };
      },
    }),
  );
  return { transport, calls };
}

describe("PaysWith", () => {
  it("says with what the bills of a customer are paid, and gives a link for them", async () => {
    const { transport, calls } = server(visa);
    const { container } = renderWithApi(
      <PaysWith customerId="c1" title="How they pay" canManage />,
      transport,
    );
    expect(await screen.findByText("their Visa card ending in 4242")).toBeInTheDocument();
    expect(screen.getByText(/It ends 03\/2030/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Make a link for them…" }));
    expect(
      await screen.findByRole("textbox", { name: "Link for keeping a way to pay" }),
    ).toHaveValue("https://panel.example.com/pay/abc");
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Stop it…" }));
    fireEvent.click(screen.getByRole("button", { name: "Stop it" }));
    expect(await screen.findByText(/They pay each bill themselves/)).toBeInTheDocument();
    expect(calls.removed).toBe(1);
  });
});

describe("HowYouPay", () => {
  it("says with what the bills are paid, and stops it after a second click", async () => {
    const { transport, calls } = server(visa);
    const { container } = renderWithApi(<HowYouPay customerId="c1" canManage />, transport);
    expect(await screen.findByText("Visa card ending in 4242")).toBeInTheDocument();
    expect(screen.getByText(/Until 03\/2030/)).toBeInTheDocument();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Stop it…" }));
    expect(calls.removed).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Stop it" }));
    expect(await screen.findByText(/You pay each bill yourself/)).toBeInTheDocument();
    expect(calls.removed).toBe(1);
  });

  it("is not there without a payment service, and changes nothing without the right", async () => {
    const { container } = renderWithApi(
      <HowYouPay customerId="c1" canManage />,
      server(undefined, false).transport,
    );
    await waitFor(() => expect(container).toBeEmptyDOMElement());
    renderWithApi(<HowYouPay customerId="c1" canManage={false} />, server(visa).transport);
    expect(await screen.findByText("Visa card ending in 4242")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });
});

type Fields = Omit<MessageInitShape<typeof InvoiceDetailsSchema>, "$typeName" | "$unknown">;

const bill = (more: Fields, moving = false) =>
  create(InvoiceDetailsSchema, {
    invoice: {
      id: "i1",
      kind: InvoiceKind.INVOICE,
      state: InvoiceState.OPEN,
      owed: { units: 1190n, currency: "EUR", decimals: 2 },
      reference: "RF40INV0001",
      movingSince: moving ? at : undefined,
    },
    parties: { seller: { name: "Ada Hosting", bank: { number: "DE89370400440532013000" } } },
    ...more,
  });
const payUrl = "https://panel.example.com/pay/abc";

describe("HowToPay", () => {
  it("offers the page for paying first, and a transfer", async () => {
    const { container } = renderWithApi(
      <HowToPay customerId="c1" details={bill({ payUrl })} />,
      server().transport,
    );
    expect(await screen.findByRole("link", { name: /^Pay €11.90 by card/ })).toHaveAttribute(
      "href",
      payUrl,
    );
    expect(screen.getByText(/^Or transfer/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("asks for no money that is on its way", async () => {
    const details = bill({}, true);
    renderWithApi(<HowToPay customerId="c1" details={details} />, server().transport);
    expect(await screen.findByText("Your payment is on its way")).toBeInTheDocument();
    expect(screen.queryByText(/Transfer/)).toBeNull();
    expect(details.invoice && stateOf(details.invoice)?.label).toBe("On its way");
  });

  it("says that it is paid by itself, and pays it now if they like", async () => {
    const { transport, calls } = server(visa, true, WayResult.ASKED);
    renderWithApi(
      <HowToPay customerId="c1" details={bill({ payUrl, takenOn: at, way: visa })} />,
      transport,
    );
    expect(
      await screen.findByText(
        /€11.90 will be taken from your Visa card ending in 4242 on January 4, 2027/,
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/ransfer/)).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: /^Pay €11.90 now with your Visa/ }));
    expect(await screen.findByRole("link", { name: "Confirm at your bank" })).toHaveAttribute(
      "href",
      payUrl,
    );
    expect(calls.paid).toEqual(["i1"]);
  });
});

describe("wayName", () => {
  it("names ways to pay in both languages", () => {
    const name = (kind: string, brand = "", last4 = "", language: "en" | "de" = "en") =>
      wayName({ kind, brand, last4 }, language);
    expect(name("card", "amex", "0005")).toBe("American Express card ending in 0005");
    expect(name("card", "visa", "4242", "de")).toBe("Visa-Karte mit den Endziffern 4242");
    expect(name("sepa_debit", "", "3000")).toBe("bank account ending in 3000");
    expect(name("paypal", "", "", "de")).toBe("PayPal-Konto");
    expect(name("revolut_pay")).toBe("Revolut Pay");
    expect(name("some_thing")).toBe("Some thing");
    expect(wayEnds({ endsMonth: 0, endsYear: 0 })).toBe("");
  });
});
