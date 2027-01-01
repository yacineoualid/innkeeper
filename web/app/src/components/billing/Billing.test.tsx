// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BillingSettingsService,
  type CreditInvoiceRequest,
  CustomerSchema,
  CustomerService,
  GetInstallationResponseSchema,
  InvoiceDetailsSchema,
  InvoiceEmailSchema,
  InvoiceKind,
  InvoiceSchema,
  InvoiceService,
  InvoiceState,
  type InvoiceTaxSchema,
  LateService,
  LateStep,
  ListAllInvoicesResponseSchema,
  ListCurrenciesResponseSchema,
  ListInvoicesResponseSchema,
  ListLateResponseSchema,
  ListSubscriptionsResponseSchema,
  MovementKind,
  PaperFormat,
  PaymentMethod,
  PaymentService,
  ReadAccountResponseSchema,
  ReadBillingSettingsResponseSchema,
  ReadInvoiceResponseSchema,
  ReadSellerResponseSchema,
  type RecordPaymentRequest,
  SaleKind,
  type SaveBillingSettingsRequest,
  type SaveDraftRequest,
  SellerService,
  SetupService,
  SubscriptionService,
  type TakeBackPaymentRequest,
} from "@innkeeper/api";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { BillsPage } from "./BillsPage.tsx";
import { BalanceText, CustomerAccount } from "./CustomerAccount.tsx";
import { DraftForm } from "./DraftForm.tsx";
import { InvoicePage } from "./InvoicePage.tsx";
import { OwnBill } from "./own/OwnBill.tsx";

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
  issuedOn: on(1, 4),
  dueOn: on(1, 18),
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
  /** The account is only there after this. */
  balance?: Promise<void>;
  after: string[];
  states: InvoiceState[];
  papers: string[];
  sent: number;
}
const none = (): Calls => ({
  drafts: [],
  issued: 0,
  credits: [],
  payments: [],
  back: [],
  settings: [],
  after: [],
  states: [],
  papers: [],
  sent: 0,
});

type Taxes = MessageInitShape<typeof InvoiceTaxSchema>[];

function server(
  calls: Calls,
  state = InvoiceState.OPEN,
  enough = true,
  taxes: Taxes = [
    { tax: { country: "DE", name: "VAT", rate: 1900 }, net: euro(1261n), amount: euro(239n) },
  ],
  kind = InvoiceKind.INVOICE,
) {
  const invoice = create(InvoiceSchema, {
    ...open,
    state,
    kind,
    number: state === InvoiceState.DRAFT ? "" : open.number,
  });
  const details = create(InvoiceDetailsSchema, {
    invoice,
    lines: [{ description: "Hosting", quantity: 3, price: euro(500n), net: euro(1261n), tax: 1 }],
    taxes,
    parties: {
      seller: { name: "Ada Hosting GmbH", bank: { number: "DE89370400440532013000" } },
      buyer: { name: "Anna", address: { lines: ["Backstraße 2"], city: "München", country: "DE" } },
    },
  });
  if (state !== InvoiceState.DRAFT) {
    details.emails = [
      create(InvoiceEmailSchema, { address: "a@b.example", askedAt: on(1, 4), sentAt: on(1, 4) }),
      create(InvoiceEmailSchema, {
        address: "c@b.example",
        askedAt: on(1, 4),
        problem: "The relay is full.",
      }),
    ];
  }
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["commerce"] }),
    });
    service(CustomerService, {
      listCustomers: () => ({
        customers: [
          { id: "c1", name: "Annas Bakery" },
          { id: "c2", name: "Berts Bikes" },
          { id: "c3", name: "Cleos Cafe", resellerId: "r1" },
        ],
      }),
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
      countInvoices: () => ({
        all: 1234,
        open: 3,
        overdue: 2,
        drafts: 1,
        owed: [{ owed: euro(4400n), overdue: euro(900n) }],
      }),
      listAllInvoices: (req) => {
        calls.after.push(req.after);
        calls.states.push(req.state);
        return create(ListAllInvoicesResponseSchema, {
          invoices: [
            { ...open, id: req.after ? "i2" : "i1", number: req.after ? "INV-0" : "INV-1" },
          ],
          more: !req.after,
        });
      },
      readInvoice: () => create(ReadInvoiceResponseSchema, { details }),
      readPaper: (req) => {
        calls.papers.push(PaperFormat[req.format]);
        if (req.format === PaperFormat.XML) {
          throw new ConnectError("this bill has no data", Code.FailedPrecondition);
        }
        return {
          paper: { name: "INV-1.pdf", type: "application/pdf", content: new Uint8Array(3) },
        };
      },
      readAnyPaper: () => {
        calls.papers.push("any");
        return {
          paper: { name: "INV-1.pdf", type: "application/pdf", content: new Uint8Array(3) },
        };
      },
      readAnyInvoice: () => ({ details }),
      sendInvoice: () => {
        calls.sent++;
        return {};
      },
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
    service(LateService, {
      listLate: () =>
        create(ListLateResponseSchema, {
          rules: { on: true, firstLetterDays: 3, suspendDays: 14 },
          bills:
            state === InvoiceState.OVERDUE
              ? [
                  {
                    customerId: "c1",
                    customerName: "Annas Bakery",
                    invoiceId: "i1",
                    number: "INV-1",
                    dueOn: on(1, 18),
                    projects: ["bakery"],
                    ahead: [
                      { step: LateStep.FIRST_LETTER, on: on(1, 21) },
                      { step: LateStep.SUSPENDED, on: on(2, 4) },
                    ],
                  },
                ]
              : [],
        }),
    });
    service(PaymentService, {
      readAccount: async () => {
        await calls.balance;
        return create(ReadAccountResponseSchema, {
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
        });
      },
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
  <InvoicePage customerId="c1" invoiceId="i1" canManage={canManage} back={null} />
);

describe("InvoicePage", () => {
  it("shows a bill, and lets nobody change it who only reads", async () => {
    const { container } = renderWithApi(page(false), server(none()));
    const paper = within(await screen.findByRole("article", { name: "Bill INV-1" }));
    expect(screen.getByText(/has to pay €9\.00 by January 18\.$/)).toBeVisible();
    expect(paper.getByText("19% VAT on €12.61")).toBeVisible();
    expect(paper.getByText("RF18539007547034")).toBeVisible();
    expect(paper.getByText("Still owed")).toBeVisible();
    expect(paper.getByText(/^Ada Hosting GmbH · Account DE89/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /Take it back|Send|payment/ })).toBeNull();
    await expectAccessible(container);
  });

  it("says what happened, and what comes of it if nobody pays", async () => {
    const { unmount } = renderWithApi(page(), server(none()));
    const steps = async (n: number) => {
      const list = await screen.findByRole("list", { name: "What happens with it" });
      await waitFor(() => expect(list.children).toHaveLength(n));
      return [...list.children].map((c) => c.textContent);
    };
    expect(await steps(3)).toEqual([
      expect.stringMatching(/^Done: SentJanuary [34], to a@b\.example$/),
      "Next: To be paidBy January 18",
      "To come: The first letter, if nobody paysOn January 21",
    ]);
    unmount();
    renderWithApi(page(), server(none(), InvoiceState.OVERDUE));
    expect(await steps(4)).toEqual([
      expect.stringMatching(/^Done: Sent/),
      "Done: Was to be paidJanuary 18",
      "Next: The first letterOn January 21",
      "To come: The project bakery stands stillOn February 4",
    ]);
    expect(screen.getByRole("button", { name: /^Write to them now/ })).toBeVisible();
    expect(screen.getByRole("button", { name: /^Give more time…/ })).toBeVisible();
  });

  it("says what is open of a bill that another program wrote, and leaves its taxes there", async () => {
    const { container } = renderWithApi(
      page(),
      server(none(), InvoiceState.OPEN, true, [], InvoiceKind.OPENING),
    );
    expect(await screen.findByRole("heading", { name: /^Open from bill INV-1/ })).toBeVisible();
    expect(screen.getByText(/It is no new bill: that one has the taxes/)).toBeVisible();
    expect(screen.getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["For", "Open"]);
    expect(screen.queryByText(/Without tax|VAT/)).toBeNull();
    expect(screen.getByRole("button", { name: "Write a payment down…" })).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Take it back…/ })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: /^Give it up…/ }));
    expect(screen.getByText(/correct it in the program that wrote it/)).toBeVisible();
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
    fireEvent.click(await screen.findByRole("button", { name: /^Take it back…/ }));
    const form = within(screen.getByRole("form", { name: "Take it back" }));
    fireEvent.click(form.getByLabelText("All that is left of it"));
    // The buttons stand below the form.
    const write = screen.getByRole("button", { name: "Write the credit note" });
    fireEvent.click(write);
    expect(form.getByText("Enter how much of a line comes back.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Back for Hosting"), { target: { value: "5" } });
    fireEvent.change(form.getByLabelText("Why"), { target: { value: "One month less" } });
    fireEvent.click(write);
    await waitFor(() => expect(calls.credits).toHaveLength(1));
    expect(calls.credits[0]).toMatchObject({
      lines: [{ line: 1, amount: euro(500n) }],
      reason: "One month less",
    });
  });
});

describe("papers", () => {
  it("downloads them, and says why it cannot", async () => {
    const calls = none();
    const saved: Blob[] = [];
    URL.createObjectURL = vi.fn((b: Blob) => {
      saved.push(b);
      return "blob:x";
    }) as typeof URL.createObjectURL;
    URL.revokeObjectURL = vi.fn();
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    renderWithApi(page(), server(calls));
    fireEvent.click(await screen.findByRole("button", { name: "Download the PDF" }));
    await waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0]).toMatchObject({ type: "application/pdf", size: 3 });
    fireEvent.click(screen.getByRole("button", { name: /^Data for programs \(XML\)/ }));
    expect(await screen.findByText(/this bill has no data/i)).toBeVisible();
    expect(calls.papers).toEqual(["PDF", "XML"]);
    expect(click).toHaveBeenCalledTimes(1);
    click.mockRestore();
  });

  it("names each place with a tax in the USA, and offers no data for programs", async () => {
    const places = [
      { place: "Texas", rate: "6.25", on: euro(1000n), amount: euro(63n) },
      { place: "Austin", rate: "2", on: euro(1000n), amount: euro(20n) },
    ];
    renderWithApi(
      page(),
      server(none(), InvoiceState.OPEN, true, [
        { tax: { kind: SaleKind.ASKED }, net: euro(1261n), amount: euro(83n), places },
      ]),
    );
    expect(await screen.findByText("Texas 6.25% on €10.00")).toBeVisible();
    expect(screen.getByText("Austin 2% on €10.00")).toBeVisible();
    expect(screen.getByRole("cell", { name: "8.25%" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Download the PDF" })).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Data for programs/ })).toBeNull();
  });

  it("says to whom it went, and sends it again", async () => {
    const calls = none();
    renderWithApi(page(), server(calls));
    // What went wrong stands on the page itself.
    expect(await screen.findByText(/did not go out: The relay is full/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: /^Send it again/ }));
    const list = screen.getByRole("list", { name: "Emails" });
    expect(within(list).getByText(/The relay is full/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Send it again" }));
    await waitFor(() => expect(calls.sent).toBe(1));
  });

  it("tells a customer how to pay, and nothing of emails", async () => {
    renderWithApi(<OwnBill customerId="c1" invoiceId="i1" />, server(none()));
    expect(await screen.findByRole("heading", { name: "How to pay" })).toBeVisible();
    expect(screen.getByLabelText("Reference")).toHaveValue("RF18539007547034");
    expect(screen.getByLabelText("Account")).toHaveValue("DE89370400440532013000");
    expect(screen.queryByText("Sent by email")).toBeNull();
  });

  it("reads the bill of a customer who is gone, and changes nothing there", async () => {
    const calls = none();
    renderWithApi(
      <InvoicePage customerId="gone" invoiceId="i1" canManage back={null} />,
      server(calls),
    );
    expect(await screen.findByText("19% VAT on €12.61")).toBeVisible();
    expect(screen.queryByRole("button", { name: /payment|back…|Send|Give it up/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Download the PDF" }));
    await waitFor(() => expect(calls.papers).toEqual(["any"]));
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
    expect(screen.getByLabelText("Currency")).toBeEnabled();
    fireEvent.change(choose, { target: { value: "s1" } });
    const line = within(screen.getByRole("group", { name: "Line 1" }));
    expect(line.getByLabelText("What it is for")).toHaveValue("Small hosting (bakery)");
    expect(line.getByLabelText("Price of one in EUR")).toHaveValue("4.00");
    expect(screen.queryByRole("group", { name: "Line 2" })).toBeNull();
    expect(screen.getByLabelText("Currency")).toBeDisabled();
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
  it("says that nothing is owed where nothing was billed yet", () => {
    const { rerender } = render(<BalanceText balances={[]} />);
    const text = "nothing. There was no bill and no payment yet.";
    expect(screen.getByText(`They owe ${text}`)).toBeVisible();
    rerender(<BalanceText balances={[]} own />);
    expect(screen.getByText(`You owe ${text}`)).toBeVisible();
  });

  it("takes a payment only once it knows what is owed, and in which currency", async () => {
    let come = () => {};
    const balance = new Promise<void>((resolve) => {
      come = resolve;
    });
    const customer = create(CustomerSchema, { id: "c1", name: "Annas Bakery" });
    renderWithApi(<CustomerAccount customer={customer} />, server({ ...none(), balance }));
    const write = await screen.findByRole("button", { name: "Write a payment down…" });
    expect(write).toBeDisabled();
    come();
    await waitFor(() => expect(write).toBeEnabled());
    fireEvent.click(write);
    expect(screen.getByLabelText("Amount in EUR")).toHaveValue("9.00");
  });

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
  it("says what is owed, and how many are late, and shows more when asked", async () => {
    const calls = none();
    const { container } = renderWithApi(
      <BillsPage canManage />,
      server(calls, InvoiceState.OPEN, false),
    );
    expect(await screen.findByText("These bills are not enough in your country")).toBeVisible();
    expect(
      await screen.findByText("€44.00 is owed, and €9.00 of it is late.", { exact: false }),
    ).toBeVisible();
    const table = await screen.findByRole("table", { name: "Bills" });
    const row = () => within(table).getAllByRole("row").slice(1);
    expect(row().map((r) => r.textContent)).toEqual([
      expect.stringMatching(/^INV-1ABAnnas Bakery.*By January 18€15\.00$/),
    ]);
    expect(screen.getByText("1 of 1,234, the newest first")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Show more" }));
    await waitFor(() => expect(row()).toHaveLength(2));
    expect(calls.after).toEqual(["", "i1"]);
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "Late 2" }));
    await waitFor(() => expect(calls.states.at(-1)).toBe(InvoiceState.OVERDUE));
  });

  it("asks for whom a new bill is", async () => {
    renderWithApi(<BillsPage canManage />, server(none()));
    fireEvent.click(await screen.findByRole("button", { name: "Write a bill" }));
    const window = within(screen.getByRole("dialog", { name: "Who is the bill for?" }));
    const names = () => window.getAllByRole("link").map((l) => l.textContent);
    await window.findByRole("link", { name: "Berts Bikes" });
    // That of a reseller buys from them.
    expect(names()).toEqual(["Annas Bakery", "Berts Bikes"]);
    fireEvent.change(window.getByLabelText("Customer"), { target: { value: "bert" } });
    expect(names()).toEqual(["Berts Bikes"]);
    fireEvent.change(window.getByLabelText("Customer"), { target: { value: "x" } });
    expect(window.getByText("No customer is called that.")).toBeVisible();
  });

  it("changes how bills are numbered, and says why it cannot", async () => {
    const calls = none();
    renderWithApi(<BillsPage canManage />, server(calls));
    fireEvent.click(await screen.findByRole("button", { name: "How bills are made" }));
    const form = within(await screen.findByRole("form", { name: "How bills are made" }));
    fireEvent.change(form.getByLabelText("Next bill"), { target: { value: "x" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(form.getByText("Enter whole numbers.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Next bill"), { target: { value: "2" } });
    fireEvent.change(form.getByLabelText("Language"), { target: { value: "de" } });
    fireEvent.change(form.getByLabelText("Time zone"), { target: { value: "Europe/Berlin" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByText(/INV-0002 was given already/)).toBeVisible();
    expect(calls.settings[0]?.settings).toMatchObject({
      language: "de",
      timeZone: "Europe/Berlin",
    });
    expect(calls.settings[0]?.settings?.invoices).toMatchObject({ prefix: "INV-", next: 2n });
  });
});
