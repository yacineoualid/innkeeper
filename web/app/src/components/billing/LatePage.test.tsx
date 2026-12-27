// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type Timestamp, timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type GiveMoreTimeRequest,
  LateService,
  LateStep,
  LateWait,
  ListLateResponseSchema,
  type SaveLateRulesRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { daysSince, dayText } from "../../lib/billing.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { LatePage } from "./LatePage.tsx";

const on = (y: number, m: number, d: number): Timestamp => timestampFromMs(Date.UTC(y, m - 1, d));
const euro = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

function server({
  letters = true,
  emails = true,
  none = false,
  blocked = LateWait.UNSPECIFIED,
} = {}) {
  const calls = {
    rules: [] as SaveLateRulesRequest[],
    time: [] as GiveMoreTimeRequest[],
    written: [] as string[],
    out: [] as { id: string; why: string }[],
    booked: 0,
  };
  const customer = (id: string, customerName: string) => ({ customerId: id, customerName });
  const transport = createRouterTransport(({ service }) => {
    service(LateService, {
      listLate: () =>
        create(ListLateResponseSchema, {
          rules: {
            on: letters,
            firstLetterDays: 3,
            since: letters ? on(2027, 1, 1) : undefined,
            suspendDays: 14,
            least: [euro(500n)],
          },
          emails,
          transfers: true,
          transfersTo: on(2027, 1, 22),
          blocked,
          bills: none
            ? []
            : [
                {
                  ...customer("c1", "Annas Bakery"),
                  invoiceId: "i1",
                  number: "INV-1",
                  owed: euro(1190n),
                  dueOn: on(2027, 1, 18),
                  letters: [{ letter: LateStep.FIRST_LETTER, sentOn: on(2027, 1, 21) }],
                  next: LateStep.SECOND_LETTER,
                  nextOn: on(2027, 1, 28),
                  projects: ["shop"],
                  suspendOn: on(2027, 2, 4),
                  tries: 2,
                  refusal: "Your card has insufficient funds.",
                  tryOn: on(2027, 1, 25),
                },
                {
                  ...customer("c2", "Berts Bikes"),
                  invoiceId: "i2",
                  number: "INV-2",
                  owed: euro(500n),
                  dueOn: on(2027, 1, 20),
                  wait: LateWait.MORE_TIME,
                  moreUntil: on(2027, 3, 1),
                  moreWhy: "called on Monday",
                },
                {
                  ...customer("c3", "Carla"),
                  invoiceId: "i3",
                  number: "INV-3",
                  owed: euro(700n),
                  dueOn: on(2027, 1, 20),
                  wait: LateWait.MOVING,
                },
                {
                  ...customer("c6", "Frieda"),
                  invoiceId: "i6",
                  number: "INV-6",
                  owed: euro(1500n),
                  dueOn: on(2027, 1, 2),
                  projects: ["blog", "wiki"],
                  suspendedOn: on(2027, 1, 20),
                },
                {
                  ...customer("c7", "Gerd"),
                  invoiceId: "i7",
                  number: "INV-7",
                  owed: euro(1500n),
                  dueOn: on(2027, 1, 3),
                  projects: ["old"],
                  next: LateStep.SUSPENDED,
                  nextOn: on(2027, 1, 25),
                  wait: blocked,
                },
                {
                  ...customer("c4", "Dora"),
                  invoiceId: "i4",
                  number: "INV-4",
                  owed: euro(900n),
                  dueOn: on(2026, 12, 1),
                  letters: [
                    { letter: LateStep.FIRST_LETTER, sentOn: on(2026, 12, 4) },
                    { letter: LateStep.SECOND_LETTER, sentOn: on(2026, 12, 11) },
                    { letter: LateStep.LAST_LETTER, sentOn: on(2026, 12, 18) },
                  ],
                  problem: "the address does not exist",
                },
              ],
          leftOut: [{ ...customer("c5", "Emil"), why: "pays twice a year", at: on(2027, 1, 2) }],
        }),
      saveLateRules: (req) => {
        calls.rules.push(req);
        return {};
      },
      giveMoreTime: (req) => {
        calls.time.push(req);
        return {};
      },
      remindNow: (req) => {
        calls.written.push(req.invoiceId);
        if (req.invoiceId === "i4") {
          throw new ConnectError("they were written to today", Code.FailedPrecondition);
        }
        return {};
      },
      sayTransfersBooked: () => {
        calls.booked++;
        return {};
      },
      leaveOut: (req) => {
        calls.out.push({ id: req.customerId, why: req.why });
        return {};
      },
    });
  });
  return { calls, transport };
}

const bill = async (name: string) => {
  const list = await screen.findByRole("list", { name: "Not paid" });
  const found = within(list)
    .getAllByRole("listitem")
    .find((l) => within(l).queryByRole("link", { name }));
  if (!found) throw new Error(`${name} is not in the list`);
  return within(found);
};

describe("LatePage", () => {
  it("says of each bill what was done, and what comes next", async () => {
    const { container } = renderWithApi(<LatePage canManage />, server().transport);
    const first = await bill("INV-1");
    expect(first.getByText("€11.90")).toBeVisible();
    expect(first.getByText(/^Due on January 18, 2027/)).toBeVisible();
    expect(first.getByText("First letter: January 21, 2027")).toBeVisible();
    expect(
      first.getByText(
        "Tried to take it twice: Your card has insufficient funds. Again on January 25, 2027.",
      ),
    ).toBeVisible();
    expect(
      first.getByText(
        "Next: the second letter on January 28, 2027. shop is suspended on February 4, 2027, if it is not paid.",
      ),
    ).toBeVisible();
    const stopped = await bill("INV-6");
    expect(
      stopped.getByText(/^blog, wiki: suspended since January 20, 2027\. With the payment/),
    ).toBeVisible();
    expect(stopped.queryByRole("button", { name: /^Write about/ })).toBeNull();
    expect(
      (await bill("INV-7")).getByText("Next: old is suspended on January 25, 2027."),
    ).toBeVisible();
    expect(
      (await bill("INV-2")).getByText("They have time until March 1, 2027. Called on Monday."),
    ).toBeVisible();
    const third = await bill("INV-3");
    expect(third.getByText("The money is on its way.")).toBeVisible();
    expect(third.queryByRole("button", { name: /^Write about/ })).toBeNull();
    const last = await bill("INV-4");
    expect(last.getByText(/^All letters went out/)).toBeVisible();
    expect(last.getByText(/did not go out: The address does not exist\./)).toBeVisible();
    await expectAccessible(container);
  });

  it("writes now, gives more time, and leaves somebody out", async () => {
    const { calls, transport } = server();
    renderWithApi(<LatePage canManage />, transport);
    const first = await bill("INV-1");
    fireEvent.click(first.getByRole("button", { name: "Write about INV-1 now" }));
    expect(await first.findByText("The letter is on its way.")).toBeVisible();
    expect(first.queryByText(/^Next:/)).toBeNull();
    const last = await bill("INV-4");
    fireEvent.click(last.getByRole("button", { name: "Write about INV-4 now" }));
    expect(await last.findByText("they were written to today", { exact: false })).toBeVisible();
    expect(calls.written).toEqual(["i1", "i4"]);

    fireEvent.click(first.getByRole("button", { name: "Give more time for INV-1" }));
    const form = within(first.getByRole("form", { name: "Give more time" }));
    fireEvent.change(form.getByLabelText("They can pay until"), {
      target: { value: "2027-03-15" },
    });
    fireEvent.change(form.getByLabelText("Why"), { target: { value: "On holiday" } });
    fireEvent.click(form.getByRole("button", { name: "Give more time" }));
    await waitFor(() => expect(calls.time).toHaveLength(1));
    const sent = calls.time[0];
    expect(sent).toMatchObject({ customerId: "c1", invoiceId: "i1", why: "On holiday" });
    expect(sent?.until && dayText(timestampDate(sent.until))).toBe("2027-03-15");

    const second = await bill("INV-2");
    fireEvent.click(second.getByRole("button", { name: "Take back the time for INV-2" }));
    await waitFor(() => expect(calls.time).toHaveLength(2));
    expect(calls.time[1]?.until).toBeUndefined();

    fireEvent.click(first.getByRole("button", { name: "Leave out Annas Bakery" }));
    const out = within(first.getByRole("form", { name: "Leave this customer out" }));
    fireEvent.click(out.getByRole("button", { name: "Leave them out" }));
    expect(await out.findByText(/^Say why/)).toBeVisible();
    fireEvent.change(out.getByLabelText("Why"), { target: { value: "Our own shop" } });
    fireEvent.click(out.getByRole("button", { name: "Leave them out" }));
    fireEvent.click(screen.getByRole("button", { name: "Stop leaving out Emil" }));
    await waitFor(() =>
      expect(calls.out).toEqual([
        { id: "c1", why: "Our own shop" },
        { id: "c5", why: "" },
      ]),
    );
  });

  it("says who would be written to before letters are turned on", async () => {
    const { calls, transport } = server({ letters: false });
    renderWithApi(<LatePage canManage />, transport);
    expect(await screen.findByText(/^2 bills are late\. Their first letters would/)).toBeVisible();
    expect(screen.queryByText(/^Next:/)).toBeNull();
    const days = screen.getByLabelText("Days until the first one");
    fireEvent.change(days, { target: { value: "0" } });
    fireEvent.click(screen.getByRole("button", { name: "Turn them on" }));
    expect(await screen.findByText(/^Enter a number of days from 1 to 60/)).toBeVisible();
    fireEvent.change(days, { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "Turn them on" }));
    await waitFor(() => expect(calls.rules).toHaveLength(1));
    expect(calls.rules[0]?.rules).toMatchObject({ on: true, firstLetterDays: 5, suspendDays: 14 });
  });

  it("says when and for how much something is suspended, or that nothing is", async () => {
    const { calls, transport } = server();
    renderWithApi(<LatePage canManage />, transport);
    const after = await screen.findByLabelText("Days after the first letter");
    const sum = screen.getByLabelText("Not for less than, in EUR");
    expect(sum).toHaveValue("5.00");
    const save = () => fireEvent.click(screen.getByRole("button", { name: "Save" }));
    fireEvent.change(after, { target: { value: "6" } });
    save();
    expect(await screen.findByText(/^Enter a number of days from 7 to 90/)).toBeVisible();
    fireEvent.change(after, { target: { value: "21" } });
    fireEvent.change(sum, { target: { value: "much" } });
    save();
    expect(await screen.findByText(/^Enter a sum in EUR/)).toBeVisible();
    fireEvent.change(sum, { target: { value: "20" } });
    save();
    await waitFor(() => expect(calls.rules).toHaveLength(1));
    expect(calls.rules[0]?.rules).toMatchObject({ suspendDays: 21, least: [euro(2000n)] });
    fireEvent.click(screen.getByLabelText("Suspend what is not paid for"));
    expect(screen.queryByLabelText("Days after the first letter")).toBeNull();
    save();
    await waitFor(() => expect(calls.rules).toHaveLength(2));
    expect(calls.rules[1]?.rules?.suspendDays).toBe(0);
  });

  it("asks for the transfers before somebody is suspended who has paid", async () => {
    const { calls, transport } = server({ blocked: LateWait.OLD_BOOKS });
    const { container } = renderWithApi(<LatePage canManage />, transport);
    expect(await screen.findByText("Nobody is suspended now")).toBeVisible();
    expect((await bill("INV-7")).getByText(/^It is time to suspend, but your books/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "All transfers until today are booked" }));
    await waitFor(() => expect(calls.booked).toBe(1));
  });

  it("only shows it to those who may not change it", async () => {
    renderWithApi(<LatePage canManage={false} />, server({ emails: false }).transport);
    await bill("INV-1");
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText(/^Innkeeper cannot send emails yet/)).toBeVisible();
    expect(screen.getByText("The first one goes out 3 days after the bill was due.")).toBeVisible();
  });

  it("says so if nothing is late", async () => {
    renderWithApi(<LatePage canManage />, server({ none: true }).transport);
    expect(await screen.findByText("Every bill was paid in time.")).toBeVisible();
  });
});

describe("daysSince", () => {
  it("counts the days of the calendar here", () => {
    const due = new Date("2027-01-18T00:00:00Z");
    expect(daysSince(due, new Date(2027, 0, 19, 0, 5))).toBe(1);
    expect(daysSince(due, new Date(2027, 0, 19, 23, 55))).toBe(1);
    expect(daysSince(due, new Date(2027, 1, 18, 12))).toBe(31);
    expect(daysSince(due, new Date(2027, 0, 17))).toBe(0);
  });
});
