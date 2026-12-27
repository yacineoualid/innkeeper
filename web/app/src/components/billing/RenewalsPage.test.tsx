// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type Timestamp, timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  CancellationService,
  EndingService,
  PriceChangeService,
  ReadRenewalsResponseSchema,
  RenewalService,
  type SetAutomaticBillingRequest,
  type SetBilledToRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { dayText } from "../../lib/billing.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { RenewalsPage } from "./RenewalsPage.tsx";

const on = (y: number, m: number, d: number): Timestamp => timestampFromMs(Date.UTC(y, m - 1, d));

function server(automatic = false, restored = false) {
  const calls = {
    automatic: [] as SetAutomaticBillingRequest[],
    days: [] as SetBilledToRequest[],
    billed: [] as string[],
    early: [] as boolean[],
    closed: [] as string[],
    stopped: [] as string[],
    reminders: [] as { days: number; short: boolean }[],
  };
  const transport = createRouterTransport(({ service }) => {
    service(PriceChangeService, {
      listPriceChanges: () => ({
        changes: [
          {
            id: "h1",
            productName: "Small hosting",
            startsOn: on(2027, 2, 10),
            applied: 2,
            asked: 1,
            declined: 1,
            without: [
              {
                subscriptionId: "s7",
                customerId: "c7",
                customerName: "Cleos Cafe",
                declined: true,
              },
            ],
          },
        ],
      }),
      stopPriceChange: (req) => {
        calls.stopped.push(req.id);
        return {};
      },
      saveReminders: (req) => {
        calls.reminders.push({ days: req.days, short: req.short });
        return {};
      },
    });
    service(CancellationService, {
      listCancellations: () => ({
        cancellations: [
          {
            id: "k1",
            receivedAt: on(2027, 1, 3),
            extraordinary: true,
            reason: "It was down.",
            name: "Emil",
            contract: "my site",
            email: "emil@example.com",
            customerId: "c5",
            customerName: "Emils Shop",
          },
        ],
      }),
      closeCancellation: (req) => {
        calls.closed.push(req.id);
        return {};
      },
    });
    service(EndingService, {
      listEndings: () => ({
        leaveEarly: true,
        endings: [
          {
            subscriptionId: "s9",
            customerId: "c1",
            customerName: "Annas Bakery",
            description: "Large (shop)",
            endsOn: on(2027, 2, 28),
            saidAt: on(2027, 1, 2),
            saidBy: "Anna",
            byCustomer: true,
          },
        ],
        moneyBack: [
          {
            customerId: "c4",
            customerName: "Dora",
            amount: { units: 2100n, currency: "EUR", decimals: 2 },
          },
        ],
      }),
      listEnded: () => ({ projects: [], remove: false, removeDays: 30 }),
      saveEndingRules: (req) => {
        calls.early.push(req.leaveEarly);
        return {};
      },
    });
    service(RenewalService, {
      readRenewals: () =>
        create(ReadRenewalsResponseSchema, {
          automatic,
          leadDays: 14,
          remindDays: 45,
          remindShort: true,
          restoredFrom: restored ? on(2027, 1, 3) : undefined,
          coming: [
            {
              customerId: "c1",
              customerName: "Annas Bakery",
              billOn: on(2027, 1, 4),
              due: true,
              lines: [
                { subscriptionId: "s1", description: "Small, fee at the beginning" },
                {
                  subscriptionId: "s1",
                  description: "Small",
                  from: on(2027, 1, 4),
                  to: on(2027, 2, 3),
                },
              ],
              gross: { units: 1500n, currency: "EUR", decimals: 2 },
            },
          ],
          undated: ["s2", "s3"].map((id) => ({
            subscriptionId: id,
            customerId: "c2",
            customerName: "Berts Bikes",
            description: `Hosting ${id}`,
            startedAt: on(2026, 11, 20),
            guess: on(2027, 1, 19),
          })),
          problems: [
            {
              customerId: "c3",
              customerName: "Carla",
              problem: "the billing details are missing",
              since: on(2027, 1, 2),
            },
          ],
        }),
      setAutomaticBilling: (req) => {
        calls.automatic.push(req);
        return {};
      },
      setBilledTo: (req) => {
        calls.days.push(req);
        if (req.subscriptionId === "s3") {
          throw new ConnectError("INV-7 is for a time until 2027-02-25", Code.FailedPrecondition);
        }
        return {};
      },
      billNow: (req) => {
        calls.billed.push(req.customerId);
        throw new ConnectError("the country is missing", Code.FailedPrecondition);
      },
    });
  });
  return { calls, transport };
}

describe("RenewalsPage", () => {
  it("shows what will be billed before it is turned on", async () => {
    const { calls, transport } = server();
    const { container } = renderWithApi(<RenewalsPage canManage />, transport);
    const table = await screen.findByRole("table", { name: "The next 30 days" });
    expect(within(table).getByText("€15.00")).toBeVisible();
    expect(within(table).getByText(/Jan 4, 2027 to Feb 3, 2027|January 4, 2027 to/)).toBeVisible();
    expect(screen.getByText("One bill is due, and goes out at once.")).toBeVisible();
    await expectAccessible(container);

    const days = screen.getByLabelText("Days before a period begins");
    fireEvent.change(days, { target: { value: "90" } });
    fireEvent.click(screen.getByRole("button", { name: "Turn them on" }));
    expect(await screen.findByText("Enter a number of days from 0 to 60.")).toBeVisible();
    fireEvent.change(days, { target: { value: "7" } });
    fireEvent.click(screen.getByRole("button", { name: "Turn them on" }));
    await waitFor(() => expect(calls.automatic).toHaveLength(1));
    expect(calls.automatic[0]).toMatchObject({ automatic: true, leadDays: 7 });
  });

  it("asks until when things are paid, and says which one failed", async () => {
    const { calls, transport } = server();
    renderWithApi(<RenewalsPage canManage />, transport);
    const first = await screen.findByLabelText("Last day that is paid: Hosting s2, Berts Bikes");
    expect(first).toHaveValue("2027-01-19");
    fireEvent.change(first, { target: { value: "2027-01-31" } });
    fireEvent.click(screen.getByRole("button", { name: "Save the days" }));
    expect(
      await screen.findByText(/Berts Bikes, Hosting s3: INV-7 is for a time until/),
    ).toBeVisible();
    expect(
      calls.days.map((d) => [d.subscriptionId, d.billedTo && dayText(timestampDate(d.billedTo))]),
    ).toEqual([
      ["s2", "2027-01-31"],
      ["s3", "2027-01-19"],
    ]);
  });

  it("shows what ends, and whom the host owes money", async () => {
    const { calls, transport } = server(true);
    renderWithApi(<RenewalsPage canManage />, transport);
    const list = await screen.findByRole("list", { name: "What ends or changes" });
    expect(list).toHaveTextContent(/Large \(shop\) · Annas Bakery.*by the customer \(Anna\)/);
    expect(screen.getByRole("list", { name: "Money to send back" })).toHaveTextContent(
      "Dora€21.00",
    );
    fireEvent.click(screen.getByLabelText(/^After their first period/));
    await waitFor(() => expect(calls.early).toEqual([false]));
  });

  it("shows other prices, and stops one", async () => {
    const { calls, transport } = server(true);
    renderWithApi(<RenewalsPage canManage />, transport);
    const list = await screen.findByRole("list", { name: "Other prices for those who have it" });
    expect(list).toHaveTextContent("2 pay it, 1 have not answered, 1 said no.");
    expect(within(list).getByText("Cleos Cafe")).toBeInTheDocument();
    fireEvent.click(within(list).getByRole("button", { name: "Stop it: Small hosting" }));
    await waitFor(() => expect(calls.stopped).toEqual(["h1"]));
  });

  it("saves when customers are reminded", async () => {
    const { calls, transport } = server(true);
    renderWithApi(<RenewalsPage canManage />, transport);
    const form = within(await screen.findByRole("form", { name: "Reminders" }));
    const days = form.getByLabelText(/^Days before a period of half a year/);
    expect(days).toHaveValue("45");
    fireEvent.change(days, { target: { value: "x" } });
    fireEvent.click(form.getByRole("button", { name: "Save the reminders" }));
    expect(await form.findByText("Enter a number of days from 0 to 90.")).toBeVisible();
    fireEvent.change(days, { target: { value: "30" } });
    fireEvent.click(form.getByLabelText(/^Remind consumers twice a year/));
    fireEvent.click(form.getByRole("button", { name: "Save the reminders" }));
    await waitFor(() => expect(calls.reminders).toEqual([{ days: 30, short: false }]));
  });

  it("shows cancellations that somebody has to look at", async () => {
    const { calls, transport } = server(true);
    renderWithApi(<RenewalsPage canManage />, transport);
    const list = await screen.findByRole("list", { name: "Cancellations that need you" });
    expect(list).toHaveTextContent("Without notice, as soon as possible");
    expect(within(list).getByRole("link", { name: "emil@example.com" })).toHaveAttribute(
      "href",
      "mailto:emil@example.com",
    );
    expect(within(list).getByRole("link", { name: "Emils Shop" })).toBeVisible();
    fireEvent.click(within(list).getByRole("button", { name: "Done: my site" }));
    await waitFor(() => expect(calls.closed).toEqual(["k1"]));
  });

  it("tries a customer again who could not be billed", async () => {
    const { calls, transport } = server(true);
    renderWithApi(<RenewalsPage canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Try again for Carla" }));
    expect(await screen.findByText(/the country is missing/i)).toBeVisible();
    expect(calls.billed).toEqual(["c3"]);
    fireEvent.click(screen.getByRole("button", { name: "Turn them off" }));
    await waitFor(() => expect(calls.automatic[0]).toMatchObject({ automatic: false }));
  });

  it("says what to do after a backup was put back", async () => {
    const { transport } = server(false, true);
    renderWithApi(<RenewalsPage canManage={false} />, transport);
    expect(await screen.findByText(/does not know the bills since/)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
