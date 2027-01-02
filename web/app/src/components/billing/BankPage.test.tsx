// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BankMatch,
  BankService,
  type BookBankEntriesRequest,
  BookBankEntriesResponseSchema,
  CustomerService,
  InvoiceService,
  InvoiceState,
  ListBankEntriesResponseSchema,
  ListCustomersResponseSchema,
  ListInvoicesResponseSchema,
  type LoadBankFileRequest,
  LoadBankFileResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BankPage } from "./BankPage.tsx";
import { codePath } from "./PayCodePicture.tsx";

const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const day = timestampFromMs(Date.UTC(2027, 0, 5));
const clear = {
  id: "e1",
  bookedOn: day,
  amount: euro(300n),
  payer: "Anna Example",
  text: "INV-1 hosting",
  customerId: "c1",
  customerName: "Annas Bakery",
  invoiceId: "i1",
  invoiceNumber: "INV-1",
  match: BankMatch.NUMBER,
  certain: true,
  owed: euro(500n),
};
const maybe = {
  ...clear,
  id: "e2",
  payer: "Somebody",
  text: "",
  match: BankMatch.AMOUNT,
  certain: false,
};
const payout = {
  id: "e4",
  bookedOn: day,
  amount: euro(4490n),
  payer: "STRIPE",
  match: BankMatch.PAYOUT,
  certain: true,
  payoutId: "po_1",
};
const unknown = { id: "e3", bookedOn: day, amount: euro(900n), payer: "The tax office" };

interface Calls {
  loads: LoadBankFileRequest[];
  books: BookBankEntriesRequest[];
  aside: string[][];
}

function server(calls: Calls, all: { id: string }[] = [clear, maybe, unknown], waiting = 5) {
  let entries = all;
  return createRouterTransport(({ service }) => {
    service(BankService, {
      listBankEntries: () => create(ListBankEntriesResponseSchema, { entries, all: waiting }),
      loadBankFile: (req) => {
        calls.loads.push(req);
        if (new TextDecoder().decode(req.content) === "bad") {
          throw new ConnectError("this is no table: it has no columns", Code.InvalidArgument);
        }
        if (!req.columns) {
          return create(LoadBankFileResponseSchema, {
            table: {
              header: ["Wann", "Wieviel", "Wer"],
              rows: [{ cells: ["04.01.2027", "5,00", "Anna"] }],
              columns: { date: 1 },
            },
          });
        }
        return create(LoadBankFileResponseSchema, { added: 2, known: 1, otherAccount: "NL91" });
      },
      bookBankEntries: (req) => {
        calls.books.push(req);
        entries = entries.filter((e) => e.id !== "e1");
        return create(BookBankEntriesResponseSchema, {
          booked: 1,
          problems: [{ entryId: "e3", problem: "this customer has no such bill" }],
        });
      },
      setAsideBankEntries: (req) => {
        calls.aside.push(req.entryIds);
        return { setAside: 1 };
      },
    });
    service(CustomerService, {
      listCustomers: () =>
        create(ListCustomersResponseSchema, { customers: [{ id: "c2", name: "Berts Bikes" }] }),
    });
    service(InvoiceService, {
      listInvoices: () =>
        create(ListInvoicesResponseSchema, {
          invoices: [
            { id: "i2", number: "INV-2", state: InvoiceState.OPEN, owed: euro(900n) },
            { id: "i3", number: "INV-3", state: InvoiceState.SETTLED },
          ],
        }),
    });
  });
}
const none = (): Calls => ({ loads: [], books: [], aside: [] });
const upload = async (text: string) =>
  fireEvent.change(await screen.findByLabelText("The bank's file"), {
    target: { files: [new File([text], "x.csv")] },
  });

describe("BankPage", () => {
  it("ticks what is clear, asks about the rest, and books what has a tick", async () => {
    const calls = none();
    const { container } = renderWithApi(<BankPage canManage />, server(calls));
    expect(await screen.findByRole("checkbox", { name: "Anna Example" })).toBeChecked();
    expect(screen.getByText(/number is in the transfer. €5.00 are owed for it/)).toBeVisible();
    // What is not clear stands first, and has no tick that one could miss.
    expect(screen.getByText("Five payments wait. One is clear.")).toBeVisible();
    const odd = within(screen.getByRole("list", { name: "Look at these" }));
    expect(odd.getByText("Somebody")).toBeVisible();
    expect(odd.getByText("Perhaps INV-1 of Annas Bakery")).toBeVisible();
    expect(odd.getByText("The tax office")).toBeVisible();
    expect(odd.queryByRole("checkbox")).toBeNull();
    expect(screen.getByText("2 more come once these are booked.")).toBeVisible();
    await expectAccessible(container);

    fireEvent.click(screen.getByRole("button", { name: "Choose… For €9.00 from The tax office" }));
    const form = within(screen.getByRole("form", { name: "Whose is it" }));
    await form.findByRole("option", { name: "Berts Bikes" });
    fireEvent.change(form.getByLabelText("Customer"), { target: { value: "c2" } });
    expect(await form.findByRole("option", { name: "INV-2, €9.00" })).toBeInTheDocument();
    expect(form.queryByRole("option", { name: /INV-3/ })).toBeNull();
    fireEvent.change(form.getByLabelText("Bill"), { target: { value: "i2" } });
    fireEvent.click(form.getByRole("button", { name: "It is theirs" }));
    expect(screen.getByRole("checkbox", { name: "The tax office" })).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Book 2 payments" }));
    expect(await screen.findByText("1 payment is booked.")).toBeVisible();
    expect(calls.books[0]?.bookings).toMatchObject([
      { entryId: "e1", customerId: "c1", invoiceId: "i1" },
      { entryId: "e3", customerId: "c2", invoiceId: "i2" },
    ]);
    expect(screen.getByText("this customer has no such bill")).toBeVisible();
  });

  it("books what was not clear once somebody says yes", async () => {
    const calls = none();
    renderWithApi(<BankPage canManage />, server(calls));
    fireEvent.click(
      await screen.findByRole("button", { name: "Yes, that one: €3.00 from Somebody" }),
    );
    fireEvent.click(screen.getByRole("checkbox", { name: "Anna Example" }));
    fireEvent.click(screen.getByRole("button", { name: "Book 1 payment" }));
    await waitFor(() => expect(calls.books).toHaveLength(1));
    expect(calls.books[0]?.bookings).toMatchObject([
      { entryId: "e2", customerId: "c1", invoiceId: "i1" },
    ]);
  });

  it("knows what Stripe paid out, unless somebody says that it is a customer's", async () => {
    const calls = none();
    renderWithApi(<BankPage canManage />, server(calls, [payout, { ...payout, id: "e5" }]));
    expect(await screen.findAllByText("What Stripe paid out to you")).toHaveLength(2);
    expect(screen.getAllByText(/It is in your books already/)).toHaveLength(2);
    fireEvent.click(screen.getAllByRole("button", { name: /^Change…/ })[1] as HTMLElement);
    const form = within(screen.getByRole("form", { name: "Whose is it" }));
    await form.findByRole("option", { name: "Berts Bikes" });
    fireEvent.change(form.getByLabelText("Customer"), { target: { value: "c2" } });
    fireEvent.click(form.getByRole("button", { name: "It is theirs" }));
    fireEvent.click(screen.getByRole("button", { name: "Book 2 payments" }));
    await waitFor(() => expect(calls.books).toHaveLength(1));
    expect(calls.books[0]?.bookings).toMatchObject([
      { entryId: "e4", customerId: "", payoutId: "po_1" },
      { entryId: "e5", customerId: "c2", payoutId: "" },
    ]);
  });

  it("asks before it forgets a payment", async () => {
    const calls = none();
    renderWithApi(<BankPage canManage />, server(calls));
    fireEvent.click(
      await screen.findByRole("button", { name: "No customer’s… €9.00 from The tax office" }),
    );
    expect(calls.aside).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Take it off the list" }));
    await waitFor(() => expect(calls.aside).toEqual([["e3"]]));
  });

  it("asks what the columns of a table are, and sends the file with the answer", async () => {
    const calls = none();
    renderWithApi(<BankPage canManage />, server(calls));
    await upload("Wann;Wieviel;Wer");
    const form = within(await screen.findByRole("form", { name: "What the columns are" }));
    expect(form.getByLabelText("Day")).toHaveValue("1");
    expect(form.getByRole("button", { name: "Load it" })).toBeDisabled();
    fireEvent.change(form.getByLabelText("Amount"), { target: { value: "2" } });
    fireEvent.change(form.getByLabelText("Who paid"), { target: { value: "3" } });
    fireEvent.click(form.getByRole("button", { name: "Load it" }));
    expect(await screen.findByText(/2 new payments are on the list. 1 was there/)).toBeVisible();
    expect(screen.getByText(/about the account NL91/)).toBeVisible();
    expect(calls.loads[1]?.columns).toMatchObject({ date: 1, amount: 2, payer: 3 });
    expect(new TextDecoder().decode(calls.loads[1]?.content)).toBe("Wann;Wieviel;Wer");
    await upload("bad");
    expect(await screen.findByText(/it has no columns/)).toBeVisible();
  });

  it("is for reading alone without the right to change it", async () => {
    renderWithApi(<BankPage canManage={false} />, server(none()));
    expect(await screen.findByText("Anna Example")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
  });

  it("says how to begin if nothing waits", async () => {
    renderWithApi(<BankPage canManage />, server(none(), [], 0));
    expect(await screen.findByText("All that came is booked.")).toBeVisible();
    expect(screen.getByText(/Download the statement of your account/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Load a file…" })).toBeVisible();
  });
});

describe("codePath", () => {
  it("draws the dark modules of each row", () => {
    // Three by three: dark dark light, light light dark, dark dark dark.
    const dark = new Uint8Array([0b11000111, 0b10000000]);
    expect(codePath({ size: 3, dark })).toBe("M0 0h2v1h-2zM2 1h1v1h-1zM0 2h3v1h-3z");
  });
});
