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
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { daysSince, dayText } from "../../lib/billing.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { LatePage } from "./LatePage.tsx";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ to, params, children }: { to: string; params?: object; children: ReactNode }) => (
    <a href={`${to} ${Object.values(params ?? {}).join(" ")}`}>{children}</a>
  ),
}));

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
            endDays: 45,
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
                  ahead: [
                    { step: LateStep.SECOND_LETTER, on: on(2027, 1, 28) },
                    { step: LateStep.LAST_LETTER, on: on(2027, 2, 3) },
                    { step: LateStep.SUSPENDED, on: on(2027, 2, 4) },
                    { step: LateStep.ENDS_LETTER, on: on(2027, 3, 14) },
                    { step: LateStep.ENDED, on: on(2027, 3, 22) },
                  ],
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
                  next: LateStep.ENDS_LETTER,
                  nextOn: on(2027, 2, 25),
                  ahead: [
                    { step: LateStep.ENDS_LETTER, on: on(2027, 2, 25) },
                    { step: LateStep.ENDED, on: on(2027, 3, 8) },
                  ],
                },
                {
                  ...customer("c9", "Ines"),
                  invoiceId: "i9",
                  number: "INV-9",
                  owed: euro(1500n),
                  dueOn: on(2026, 10, 2),
                  endedOn: on(2027, 1, 11),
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
                  ahead: [{ step: LateStep.SUSPENDED, on: on(2027, 1, 25) }],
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

const course = (b: Awaited<ReturnType<typeof bill>>, number: string) =>
  within(b.getByRole("list", { name: `Where ${number} stands` }))
    .getAllByRole("listitem")
    .map((l) => l.textContent);

/** Opens the window about letters. */
const letters = async (button = "How letters go out") => {
  fireEvent.click(await screen.findByRole("button", { name: button }));
  return screen.getByRole("dialog", { name: "How letters go out" });
};

describe("LatePage", () => {
  it("says of each bill where it stands, and what comes on which day", async () => {
    const { container } = renderWithApi(<LatePage canManage />, server().transport);
    expect(
      await screen.findByText("Seven bills, €77.90 together. Letters go out by themselves."),
    ).toBeVisible();
    const first = await bill("INV-1");
    expect(first.getByText("€11.90")).toBeVisible();
    expect(first.getByText(/, for shop\. Was to be paid on January 18\.$/)).toBeVisible();
    expect(course(first, "INV-1")).toEqual([
      "Done: First letterJanuary 21",
      "Next: Second letterJanuary 28",
      "To come: Last letterFebruary 3",
      "To come: Stands stillFebruary 4",
      "To come: EndsMarch 22",
    ]);
    expect(
      first.getByText(
        "We tried to take it twice: Your card has insufficient funds. Again on January 25.",
      ),
    ).toBeVisible();
    const stopped = await bill("INV-6");
    expect(course(stopped, "INV-6")).toEqual(["Done: Stands stillJanuary 20", "Next: EndsMarch 8"]);
    expect(stopped.getByText("It goes on by itself once they have paid.")).toBeVisible();
    expect(stopped.getByRole("button", { name: /^Give more time/ })).toBeVisible();
    expect(stopped.queryByRole("button", { name: /^Write to them now/ })).toBeNull();
    const over = await bill("INV-9");
    expect(course(over, "INV-9")).toEqual(["Done: EndedJanuary 11"]);
    expect(over.queryByRole("button", { name: /^Write to them|^Give more time/ })).toBeNull();
    expect(
      (await bill("INV-2")).getByText("More time until March 1: “Called on Monday.”"),
    ).toBeVisible();
    const third = await bill("INV-3");
    expect(third.getByText("The money is on its way.")).toBeVisible();
    expect(third.queryByRole("button", { name: /^Write to them now/ })).toBeNull();
    const last = await bill("INV-4");
    expect(last.getByText(/^All letters went out/)).toBeVisible();
    expect(last.getByText(/did not go out: The address does not exist\./)).toBeVisible();
    await expectAccessible(container);
  });

  it("writes now, gives more time, and leaves somebody out", async () => {
    const { calls, transport } = server();
    renderWithApi(<LatePage canManage />, transport);
    const first = await bill("INV-1");
    fireEvent.click(first.getByRole("button", { name: "Write to them now about INV-1" }));
    expect(await first.findByText("The letter is on its way.")).toBeVisible();
    const last = await bill("INV-4");
    fireEvent.click(last.getByRole("button", { name: "Write to them now about INV-4" }));
    expect(await last.findByText("they were written to today", { exact: false })).toBeVisible();
    expect(calls.written).toEqual(["i1", "i4"]);

    fireEvent.click(first.getByRole("button", { name: "Give more time… for INV-1" }));
    const time = within(screen.getByRole("dialog", { name: "More time for INV-1" }));
    fireEvent.change(time.getByLabelText("They can pay until"), {
      target: { value: "2027-03-15" },
    });
    fireEvent.change(time.getByLabelText("Why"), { target: { value: "On holiday" } });
    fireEvent.click(time.getByRole("button", { name: "Give more time" }));
    await waitFor(() => expect(calls.time).toHaveLength(1));
    const sent = calls.time[0];
    expect(sent).toMatchObject({ customerId: "c1", invoiceId: "i1", why: "On holiday" });
    expect(sent?.until && dayText(timestampDate(sent.until))).toBe("2027-03-15");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    const second = await bill("INV-2");
    fireEvent.click(second.getByRole("button", { name: "Take the time back for INV-2" }));
    await waitFor(() => expect(calls.time).toHaveLength(2));
    expect(calls.time[1]?.until).toBeUndefined();

    fireEvent.click(first.getByRole("button", { name: "Leave them out… Annas Bakery" }));
    const out = within(screen.getByRole("dialog", { name: "Leave Annas Bakery out?" }));
    fireEvent.click(out.getByRole("button", { name: "Leave them out" }));
    expect(await out.findByText(/^Say why/)).toBeVisible();
    fireEvent.change(out.getByLabelText("Why"), { target: { value: "Our own shop" } });
    fireEvent.click(out.getByRole("button", { name: "Leave them out" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Take back: Emil" }));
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
    // Nothing of it comes, so it is not said as if it did.
    expect(course(await bill("INV-1"), "INV-1")).toEqual(["Done: First letterJanuary 21"]);
    const window = within(await letters("Turn letters on…"));
    expect(window.getByText(/^2 bills are late\. Their first letters would/)).toBeVisible();
    const days = window.getByLabelText("Days until the first one");
    fireEvent.change(days, { target: { value: "0" } });
    fireEvent.click(window.getByRole("button", { name: "Turn them on" }));
    expect(await window.findByText(/^Enter a number of days from 1 to 60/)).toBeVisible();
    fireEvent.change(days, { target: { value: "5" } });
    fireEvent.click(window.getByRole("button", { name: "Turn them on" }));
    await waitFor(() => expect(calls.rules).toHaveLength(1));
    expect(calls.rules[0]?.rules).toMatchObject({
      on: true,
      firstLetterDays: 5,
      suspendDays: 14,
      endDays: 45,
    });
  });

  it("says when and for how much something is suspended, or that nothing is", async () => {
    const { calls, transport } = server();
    renderWithApi(<LatePage canManage />, transport);
    // It closes once it is saved.
    const open = () => letters();
    await open();
    const after = screen.getByLabelText("Days after the first letter");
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
    const end = screen.getByLabelText("Days after it was suspended");
    fireEvent.change(end, { target: { value: "13" } });
    save();
    expect(await screen.findByText(/^Enter a number of days from 14 to 365/)).toBeVisible();
    fireEvent.change(end, { target: { value: "60" } });
    save();
    await waitFor(() => expect(calls.rules).toHaveLength(1));
    expect(calls.rules[0]?.rules).toMatchObject({
      suspendDays: 21,
      endDays: 60,
      least: [euro(2000n)],
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await open();
    fireEvent.click(screen.getByLabelText("End what stays unpaid"));
    expect(screen.queryByLabelText("Days after it was suspended")).toBeNull();
    save();
    await waitFor(() => expect(calls.rules).toHaveLength(2));
    expect(calls.rules[1]?.rules).toMatchObject({ suspendDays: 14, endDays: 0 });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await open();
    fireEvent.click(screen.getByLabelText("Suspend what is not paid for"));
    expect(screen.queryByLabelText("Days after the first letter")).toBeNull();
    save();
    await waitFor(() => expect(calls.rules).toHaveLength(3));
    expect(calls.rules[2]?.rules).toMatchObject({ suspendDays: 0, endDays: 0 });
  });

  it("asks for the transfers before somebody is suspended who has paid", async () => {
    const { calls, transport } = server({ blocked: LateWait.OLD_BOOKS });
    const { container } = renderWithApi(<LatePage canManage />, transport);
    expect(await screen.findByText("Nothing is suspended or ends now")).toBeVisible();
    expect(
      (await bill("INV-7")).getByText(/^It is time for the next step, but your books/),
    ).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "All transfers until today are booked" }));
    await waitFor(() => expect(calls.booked).toBe(1));
  });

  it("only shows it to those who may not change it", async () => {
    renderWithApi(<LatePage canManage={false} />, server({ emails: false }).transport);
    await bill("INV-1");
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(screen.getByText("Innkeeper cannot send emails yet")).toBeVisible();
    const window = within(await letters());
    expect(window.getByText(/^The first letter goes out 3 days after a bill/)).toBeVisible();
    expect(window.queryByRole("textbox")).toBeNull();
  });

  it("says so if nothing is late", async () => {
    renderWithApi(<LatePage canManage />, server({ none: true }).transport);
    expect(await screen.findByText("Every bill was paid in time")).toBeVisible();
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
