// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BillingSettingsService,
  type CreditInvoiceRequest,
  CustomerSchema,
  GetInstallationResponseSchema,
  InvoiceDetailsSchema,
  InvoiceKind,
  InvoiceSchema,
  InvoiceService,
  InvoiceState,
  ListAllInvoicesResponseSchema,
  ListCurrenciesResponseSchema,
  ListInvoicesResponseSchema,
  ListSubscriptionsResponseSchema,
  MovementKind,
  PaymentMethod,
  PaymentService,
  ReadAccountResponseSchema,
  ReadBillingSettingsResponseSchema,
  ReadInvoiceResponseSchema,
  ReadSellerResponseSchema,
  type RecordPaymentRequest,
  type SaveBillingSettingsRequest,
  type SaveDraftRequest,
  SellerService,
  SetupService,
  SubscriptionService,
  type TakeBackPaymentRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { BillsPage } from "./BillsPage.tsx";
import { CustomerAccount } from "./CustomerAccount.tsx";
import { DraftForm } from "./DraftForm.tsx";
import { InvoicePage } from "./InvoicePage.tsx";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ to, params, children }: { to: string; params?: object; children: ReactNode }) => (
    <a href={`${to} ${Object.values(params ?? {}).join(" ")}`}>{children}</a>
  ),
  useNavigate: () => async () => {},
}));

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const on = (month: number, day: number) => timestampFromMs(Date.UTC(2027, month - 1, day));
const open = create(InvoiceSchema, {
  id: "i1",
  kind: InvoiceKind.INVOICE,
  state: InvoiceState.OPEN,
  number: "INV-1",
  issuedAt: on(1, 4),
  dueAt: on(1, 18),
  net: euro(1261n),
  tax: euro(239n),
  gross: euro(1500n),
  owed: euro(900n),
  customerId: "c1",
  customerName: "Annas Bakery",
  reference: "RF18539007547034",
});

interface Calls {
  drafts: SaveDraftRequest[];
  issued: number;
  credits: CreditInvoiceRequest[];
  payments: RecordPaymentRequest[];
  back: TakeBackPaymentRequest[];
  settings: SaveBillingSettingsRequest[];
  after: string[];
}
const none = (): Calls => ({
  drafts: [],
  issued: 0,
  credits: [],
  payments: [],
  back: [],
  settings: [],
  after: [],
});

function server(calls: Calls, state = InvoiceState.OPEN, enough = true) {
  const invoice = create(InvoiceSchema, {
    ...open,
    state,
    number: state === InvoiceState.DRAFT ? "" : open.number,
  });
  const details = create(InvoiceDetailsSchema, {
    invoice,
    lines: [{ description: "Hosting", quantity: 3, price: euro(500n), net: euro(1261n), tax: 1 }],
    taxes: [
      { tax: { country: "DE", name: "VAT", rate: 1900 }, net: euro(1261n), amount: euro(239n) },
    ],
    parties: {
      seller: { name: "Ada Hosting GmbH" },
      buyer: { name: "Anna", address: { lines: ["Backstraße 2"], city: "München", country: "DE" } },
    },
  });
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["commerce"] }),
    });
    service(SellerService, {
      readSeller: () => create(ReadSellerResponseSchema, { seller: { currency: "EUR" } }),
      listCurrencies: () =>
        create(ListCurrenciesResponseSchema, {
          currencies: [
            { code: "EUR", name: "Euro", decimals: 2 },
            { code: "JPY", name: "Yen", decimals: 0 },
          ],
        }),
    });
    service(SubscriptionService, {
      listSubscriptions: () =>
        create(ListSubscriptionsResponseSchema, {
          subscriptions: [
            {
              id: "s1",
              productName: "Small hosting",
              projectName: "bakery",
              price: { amount: euro(500n), taxIncluded: true },
              agreed: euro(400n),
            },
          ],
        }),
    });
    service(BillingSettingsService, {
      readBillingSettings: () =>
        create(ReadBillingSettingsResponseSchema, {
          settings: {
            invoices: { prefix: "INV-", digits: 4, next: 2n, example: "INV-0002" },
            creditNotes: { prefix: "CN-", digits: 4, next: 1n, example: "CN-0001" },
            dueDays: 14,
          },
          rule: { country: "IT", enough, text: "In Italy, …", source: "https://example.com/it" },
        }),
      saveBillingSettings: (req) => {
        calls.settings.push(req);
        throw new ConnectError("INV-0002 was given already", Code.FailedPrecondition);
      },
    });
    service(InvoiceService, {
      listInvoices: () => create(ListInvoicesResponseSchema, { invoices: [open] }),
      listAllInvoices: (req) => {
        calls.after.push(req.after);
        return create(ListAllInvoicesResponseSchema, {
          invoices: [
            { ...open, id: req.after ? "i2" : "i1", number: req.after ? "INV-0" : "INV-1" },
          ],
          more: !req.after,
        });
      },
      readInvoice: () => create(ReadInvoiceResponseSchema, { details }),
      saveDraft: (req) => {
        calls.drafts.push(req);
        return { details };
      },
      issueInvoice: () => {
        calls.issued++;
        return { details };
      },
      creditInvoice: (req) => {
        calls.credits.push(req);
        return {};
      },
    });
    service(PaymentService, {
      readAccount: () =>
        create(ReadAccountResponseSchema, {
          balances: [{ owed: euro(900n), overdue: euro(900n), credit: euro(0n) }],
          movements: [
            {
              id: "m1",
              kind: MovementKind.RECEIVED,
              at: on(1, 5),
              amount: euro(-600n),
              method: PaymentMethod.TRANSFER,
              note: "RF18",
              by: "Ada",
            },
          ],
        }),
      recordPayment: (req) => {
        calls.payments.push(req);
        return {};
      },
      takeBackPayment: (req) => {
        calls.back.push(req);
        return {};
      },
    });
    signedIn(service, { permissions: ["billing.read", "sales.read", "sales.manage"] });
  });
}

const page = (canManage = true) => (
  <InvoicePage customerId="c1" invoiceId="i1" area="console" canManage={canManage} back={null} />
);

describe("InvoicePage", () => {
  it("shows a bill, and lets nobody change it who only reads", async () => {
    const { container } = renderWithApi(page(false), server(none()));
    expect(await screen.findByText("€9.00 to be paid by January 18, 2027.")).toBeVisible();
    expect(screen.getByText("19% VAT on €12.61")).toBeVisible();
    expect(screen.getByText("RF18539007547034")).toBeVisible();
    expect(screen.getByText("Still owed")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    await expectAccessible(container);
  });

  it("asks before it issues a draft", async () => {
    const calls = none();
    renderWithApi(page(), server(calls, InvoiceState.DRAFT));
    fireEvent.click(await screen.findByRole("button", { name: "Issue it…" }));
    expect(screen.getByText(/does not change any more/)).toBeVisible();
    expect(calls.issued).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Issue it" }));
    await waitFor(() => expect(calls.issued).toBe(1));
  });

  it("writes a payment down for what is owed, with one key for each form", async () => {
    const calls = none();
    renderWithApi(page(), server(calls));
    fireEvent.click(await screen.findByRole("button", { name: "Write a payment down…" }));
    const form = within(screen.getByRole("form", { name: "Write a payment down" }));
    expect(form.getByLabelText("Amount in EUR")).toHaveValue("9.00");
    fireEvent.change(form.getByLabelText("Amount in EUR"), { target: { value: "0" } });
    fireEvent.click(form.getByRole("button", { name: "Write it down" }));
    expect(form.getByText("Enter an amount above zero.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Amount in EUR"), { target: { value: "8,50" } });
    fireEvent.change(form.getByLabelText("Day on which it came"), {
      target: { value: "2027-01-05" },
    });
    fireEvent.click(form.getByRole("button", { name: "Write it down" }));
    await waitFor(() => expect(calls.payments).toHaveLength(1));
    const sent = calls.payments[0];
    expect(sent).toMatchObject({ customerId: "c1", invoiceId: "i1", amount: euro(850n) });
    expect(sent?.key).toMatch(/^[0-9a-f-]{36}$/);
    expect(sent?.receivedOn && timestampDate(sent.receivedOn).toISOString()).toMatch(/^2027-01-05/);
  });

  it("takes a part of a line back, or all of it", async () => {
    const calls = none();
    renderWithApi(page(), server(calls));
    fireEvent.click(await screen.findByRole("button", { name: "Take it back…" }));
    const form = within(screen.getByRole("form", { name: "Take it back" }));
    fireEvent.click(form.getByLabelText("All that is left of it"));
    fireEvent.click(form.getByRole("button", { name: "Write the credit note" }));
    expect(form.getByText("Enter how much of a line comes back.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Back for Hosting"), { target: { value: "5" } });
    fireEvent.change(form.getByLabelText("Why"), { target: { value: "One month less" } });
    fireEvent.click(form.getByRole("button", { name: "Write the credit note" }));
    await waitFor(() => expect(calls.credits).toHaveLength(1));
    expect(calls.credits[0]).toMatchObject({
      lines: [{ line: 1, amount: euro(500n) }],
      reason: "One month less",
    });
  });
});

describe("DraftForm", () => {
  it("puts what the customer has in the place of an empty line, at their price", async () => {
    const calls = none();
    const done = vi.fn(async () => {});
    const { container } = renderWithApi(
      <DraftForm customerId="c1" onDone={done} onCancel={() => {}} />,
      server(calls),
    );
    const choose = await screen.findByLabelText("Add what they have");
    fireEvent.change(choose, { target: { value: "s1" } });
    const line = within(screen.getByRole("group", { name: "Line 1" }));
    expect(line.getByLabelText("What it is for")).toHaveValue("Small hosting (bakery)");
    expect(line.getByLabelText("Price of one in EUR")).toHaveValue("4.00");
    expect(screen.queryByRole("group", { name: "Line 2" })).toBeNull();
    await expectAccessible(container);
    fireEvent.change(line.getByLabelText("How many"), { target: { value: "1.5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save the draft" }));
    expect(screen.getByText("Line 1: enter how many, as a whole number.")).toBeVisible();
    fireEvent.change(line.getByLabelText("How many"), { target: { value: "2" } });
    fireEvent.click(screen.getByRole("button", { name: "Save the draft" }));
    await waitFor(() => expect(done).toHaveBeenCalled());
    expect(calls.drafts[0]).toMatchObject({
      customerId: "c1",
      invoiceId: "",
      lines: [{ quantity: 2, price: euro(400n), subscriptionId: "s1", taxIncluded: true }],
    });
  });
});

describe("CustomerAccount", () => {
  it("says what is owed, and takes a payment back with a reason", async () => {
    const calls = none();
    const customer = create(CustomerSchema, { id: "c1", name: "Annas Bakery" });
    renderWithApi(<CustomerAccount customer={customer} />, server(calls));
    expect(await screen.findByText(/of which €9\.00 should have been paid by now/)).toBeVisible();
    fireEvent.click(await screen.findByText("All that moved"));
    fireEvent.click(screen.getByRole("button", { name: "Take back…" }));
    const form = within(screen.getByRole("form", { name: "Take the payment back" }));
    fireEvent.change(form.getByLabelText("Why"), { target: { value: "The bank did" } });
    fireEvent.click(form.getByRole("button", { name: "Take the payment back" }));
    await waitFor(() =>
      expect(calls.back[0]).toMatchObject({
        customerId: "c1",
        movementId: "m1",
        why: "The bank did",
      }),
    );
  });
});

describe("BillsPage", () => {
  it("warns where these bills are not enough, and shows more when asked", async () => {
    const calls = none();
    renderWithApi(<BillsPage canManage />, server(calls, InvoiceState.OPEN, false));
    expect(await screen.findByText("These bills are not enough in your country")).toBeVisible();
    const list = await screen.findByRole("list", { name: "Bills" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Show more" }));
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(2));
    expect(calls.after).toEqual(["", "i1"]);
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
  });

  it("changes how bills are numbered, and says why it cannot", async () => {
    const calls = none();
    renderWithApi(<BillsPage canManage />, server(calls));
    fireEvent.click(await screen.findByRole("button", { name: "Change…" }));
    const form = within(screen.getByRole("form", { name: "How bills are numbered" }));
    fireEvent.change(form.getByLabelText("Next bill"), { target: { value: "x" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(form.getByText("Enter whole numbers.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Next bill"), { target: { value: "2" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByText(/INV-0002 was given already/)).toBeVisible();
    expect(calls.settings[0]?.settings?.invoices).toMatchObject({ prefix: "INV-", next: 2n });
  });
});
