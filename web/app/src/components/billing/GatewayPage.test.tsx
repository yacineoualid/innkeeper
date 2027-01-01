// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport, type Transport } from "@connectrpc/connect";
import {
  BankService,
  type ConnectGatewayRequest,
  CustomerService,
  GatewaySchema,
  GatewayService,
  InvoiceService,
  type PlaceLostPaymentRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BankPage } from "./BankPage.tsx";
import { GatewayPage } from "./GatewayPage.tsx";

type Fields = Omit<MessageInitShape<typeof GatewaySchema>, "$typeName" | "$unknown">;

const rights = [
  { name: "Payment Intents", write: true, why: "to have a bill paid", optional: false },
  { name: "Payouts", write: false, why: "to compare what reaches your bank", optional: false },
  { name: "Tax Settings", write: false, why: "for taxes in the USA", optional: true },
];

function server(gateway?: Fields) {
  let now = gateway && create(GatewaySchema, { ...connected, ...gateway });
  const calls = { keys: [] as ConnectGatewayRequest[], trial: [] as string[], ended: 0, checks: 0 };
  const transport = createRouterTransport(({ service }) => {
    service(GatewayService, {
      readGateway: () => ({ gateway: now, rights }),
      connectGateway: (req) => {
        if (req.secretKey.startsWith("sk_")) {
          throw new ConnectError("this is the secret key", Code.InvalidArgument);
        }
        calls.keys.push(req);
        now = create(GatewaySchema, connected);
        return { gateway: now };
      },
      checkGateway: () => {
        calls.checks++;
        now = create(GatewaySchema, connected);
        return { gateway: now };
      },
      setTrialCustomer: (req) => {
        calls.trial.push(req.customerId);
        if (now) now.trialCustomerId = req.customerId;
        return {};
      },
      disconnectGateway: () => {
        calls.ended++;
        now = undefined;
        return {};
      },
    });
    service(CustomerService, {
      listCustomers: () => ({ customers: [{ id: "c1", name: "Annas Bakery" }] }),
    });
  });
  return { calls, transport };
}

const connected = {
  service: "stripe",
  accountId: "acct_1",
  accountName: "Ada Hosting",
  real: true,
  publicKey: "pk_live_1",
  keyHint: "eup1",
  connectedAt: timestampFromMs(Date.UTC(2027, 0, 4)),
  checkedAt: timestampFromMs(Date.UTC(2027, 0, 5)),
};

const show = (transport: Transport, canManage = true) =>
  renderWithApi(
    <StepUpProvider>
      <GatewayPage canManage={canManage} />
    </StepUpProvider>,
    transport,
  );

describe("after a backup", () => {
  it("says that nobody can pay yet, and asks whose a payment is whose bill is gone", async () => {
    const placed: PlaceLostPaymentRequest[] = [];
    const transport = createRouterTransport(({ service }) => {
      service(GatewayService, {
        readGateway: () => ({
          gateway: { ...connected, catchingUp: true },
          lost: placed.length
            ? []
            : [
                {
                  paymentId: "pi_1",
                  invoiceNumber: "INV-7",
                  amount: { units: 5000n, currency: "EUR", decimals: 2 },
                  paidAt: connected.connectedAt,
                  customerName: "Annas Bakery",
                },
              ],
        }),
        placeLostPayment: (req) => {
          placed.push(req);
          return {};
        },
      });
      service(CustomerService, {
        listCustomers: () => ({ customers: [{ id: "c1", name: "Annas Bakery" }] }),
      });
      service(InvoiceService, { listInvoices: () => ({ invoices: [] }) });
      service(BankService, { listBankEntries: () => ({}) });
    });
    const keys = show(transport);
    expect(await screen.findByText(/so that nobody pays twice/)).toBeInTheDocument();
    expect(screen.queryByText(/Your customers can pay their bills by card/)).toBeNull();
    // What came is with the payments.
    expect(screen.getByRole("link", { name: "Payments" })).toBeInTheDocument();
    await expectAccessible(keys.container);
    keys.unmount();
    const { container } = renderWithApi(<BankPage canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Take the €50.00 off the list" }));
    await expectAccessible(container);
    expect(screen.getByText(/if you gave the money back at Stripe/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Say whose the €50.00 are" }));
    const form = within(screen.getByRole("form", { name: "Whose is it" }));
    await form.findByRole("option", { name: "Annas Bakery" });
    fireEvent.change(form.getByLabelText("Customer"), { target: { value: "c1" } });
    fireEvent.click(form.getByRole("button", { name: "It is theirs" }));
    await waitFor(() => expect(placed).toHaveLength(1));
    expect(placed[0]).toMatchObject({ paymentId: "pi_1", customerId: "c1", invoiceId: "" });
    await waitFor(() => expect(screen.queryByText("INV-7")).toBeNull());
  });
});

describe("GatewayPage", () => {
  it("connects Stripe with two keys, and says which rights they need", async () => {
    const { calls, transport } = server();
    const { container } = show(transport);
    fireEvent.click(await screen.findByRole("button", { name: "Connect Stripe…" }));
    const form = screen.getByRole("form", { name: "Connect Stripe" });
    expect(within(form).getByText("to compare what reaches your bank")).toBeInTheDocument();
    expect(within(form).getAllByText("Read")).toHaveLength(2);
    await expectAccessible(container);

    fireEvent.click(within(form).getByRole("button", { name: "Connect" }));
    expect(await within(form).findByText("Enter both keys.")).toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("Publishable key"), {
      target: { value: "pk_live_1" },
    });
    const secret = within(form).getByLabelText("Restricted key");
    expect(secret).toHaveAttribute("type", "password");
    fireEvent.change(secret, { target: { value: "sk_live_1" } });
    fireEvent.click(within(form).getByRole("button", { name: "Connect" }));
    expect(await within(form).findByText(/this is the secret key/i)).toBeInTheDocument();
    fireEvent.change(secret, { target: { value: "rk_live_1" } });
    fireEvent.click(within(form).getByRole("button", { name: "Connect" }));
    expect(await screen.findByText("Ada Hosting (acct_1)")).toBeInTheDocument();
    expect(calls.keys[0]).toMatchObject({
      service: "stripe",
      publicKey: "pk_live_1",
      secretKey: "rk_live_1",
    });
    expect(screen.queryByText(/this is for trying out/i)).toBeNull();
  });

  it("says what is wrong with a key, and since when", async () => {
    const { calls, transport } = server({ missing: ["Payouts", "Tax Settings"] });
    const { container } = show(transport);
    expect(await screen.findByText(/so nobody can pay yet/)).toBeInTheDocument();
    expect(screen.getByText(/Add at Stripe: Payouts \(Read\)/)).toBeInTheDocument();
    expect(screen.getAllByText("Missing")).toHaveLength(2);
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Check the key" }));
    await waitFor(() => expect(screen.queryByText(/so nobody can pay yet/)).toBeNull());
    expect(calls.checks).toBe(1);
  });

  it("disconnects only after a second click", async () => {
    const { calls, transport } = server({
      problem: "Stripe does not take the key any more.",
      problemSince: timestampFromMs(Date.UTC(2027, 0, 6)),
    });
    show(transport);
    expect(await screen.findByText(/nobody can pay$/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Disconnect…" }));
    expect(calls.ended).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Disconnect Stripe" }));
    expect(await screen.findByRole("button", { name: "Connect Stripe…" })).toBeInTheDocument();
    expect(calls.ended).toBe(1);
  });

  it("asks who tries it, as long as no real money moves", async () => {
    const { calls, transport } = server({ real: false });
    const { container } = show(transport);
    expect(await screen.findByText("This is for trying out")).toBeInTheDocument();
    const customer = await screen.findByLabelText("Customer");
    await screen.findByRole("option", { name: "Annas Bakery" });
    fireEvent.change(customer, { target: { value: "c1" } });
    await waitFor(() => expect(calls.trial).toEqual(["c1"]));
    await expectAccessible(container);
  });

  it("only shows it to those who may not change it", async () => {
    const { transport } = server({ real: false, trialCustomerName: "Annas Bakery" });
    show(transport, false);
    expect(await screen.findByText("Annas Bakery")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
