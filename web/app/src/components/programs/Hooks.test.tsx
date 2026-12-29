// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  DeliverySchema,
  DeliveryState,
  EventTypeSchema,
  type Hook,
  HookSchema,
  HookService,
  HookStop,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { grouped, howItIs } from "../../lib/hooks.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { Hooks } from "./Hooks.tsx";

const when = timestampFromDate(new Date("2026-12-28T10:00:00Z"));
const types = [
  ["customer.created", "There is a new customer"],
  ["bill.settled", "Nothing is owed on a bill any more"],
  ["credit_note.issued", "There is a new credit note"],
  ["new.thing", "Something new"],
].map(([id, about]) => create(EventTypeSchema, { id, about }));

const books = create(HookSchema, {
  id: "h1",
  name: "Books",
  url: "https://books.example.com/in",
  types: ["bill.settled"],
  madeAt: when,
  workedAt: when,
});

function show(hooks: Hook[], resellerId?: string) {
  const calls: [string, unknown][] = [];
  const heard =
    <T,>(name: string, answer: T) =>
    (req: unknown) => {
      calls.push([name, req]);
      return answer;
    };
  const sent = create(DeliverySchema, {
    id: "d1",
    event: { id: "e1", type: "bill.settled", timestamp: when },
    body: '{"id":"e1"}',
    state: DeliveryState.FAILED,
    status: 500,
    answer: "out of coffee",
    problem: "It answered 500 Internal Server Error.",
    tries: 10,
    triedAt: when,
  });
  renderWithApi(
    <StepUpProvider>
      <Hooks resellerId={resellerId} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(HookService, {
        listHooks: () => ({ hooks, types, most: 20 }),
        createHook: heard("create", { hook: { name: "Books" }, secret: "whsec_abc" }),
        changeHook: heard("change", {}),
        newHookSecret: heard("secret", { secret: "whsec_new" }),
        stopHook: heard("stop", {}),
        letHookGoOn: heard("go on", {}),
        removeHook: heard("remove", {}),
        listDeliveries: heard("list", { deliveries: [sent], more: true }),
        tryHook: heard("try", { delivery: { ...sent, status: 200, state: DeliveryState.DONE } }),
        sendAgain: heard("again", { delivery: sent }),
      });
    }),
  );
  return calls;
}

describe("webhooks", () => {
  it("makes one, and shows its secret once", async () => {
    const calls = show([]);
    expect(await screen.findByText("There is none yet.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Make a webhook…" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Books" } });
    fireEvent.change(screen.getByLabelText("Address"), {
      target: { value: "https://books.example.com/in" },
    });
    fireEvent.click(screen.getByRole("radio", { name: "Only some things" }));
    const save = screen.getByRole("button", { name: "Make it, with a secret" });
    expect(save).toBeDisabled();
    const bills = screen.getByRole("group", { name: "Bills and payments" });
    expect(within(bills).getAllByRole("checkbox")).toHaveLength(2);
    fireEvent.click(within(bills).getByLabelText("Nothing is owed on a bill any more"));
    fireEvent.click(screen.getByLabelText("It may be a machine in a private network"));
    fireEvent.click(save);
    expect(await screen.findByLabelText("Secret")).toHaveValue("whsec_abc");
    expect(calls[0]).toMatchObject([
      "create",
      { name: "Books", url: "https://books.example.com/in", types: ["bill.settled"], inside: true },
    ]);
    fireEvent.click(screen.getByRole("button", { name: "I have it" }));
    expect(screen.queryByLabelText("Secret")).toBeNull();
  });

  it("calls only the internet for a reseller", async () => {
    const calls = show([books], "agency");
    fireEvent.click(await screen.findByRole("button", { name: "Change…: Books" }));
    expect(screen.queryByLabelText("It may be a machine in a private network")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Make a webhook…" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Shop" } });
    fireEvent.change(screen.getByLabelText("Address"), {
      target: { value: "https://shop.example.com/in" },
    });
    expect(screen.queryByLabelText("It may be a machine in a private network")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Make it, with a secret" }));
    expect(await screen.findByLabelText("Secret")).toBeVisible();
    expect(calls[0]).toMatchObject(["create", { resellerId: "agency", inside: false }]);
  });

  it("asks for everything if nobody chooses", async () => {
    const calls = show([books]);
    fireEvent.click(await screen.findByRole("button", { name: "Change…: Books" }));
    expect(screen.getByRole("radio", { name: "Only some things" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "Everything" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0]).toMatchObject(["change", { id: "h1", name: "Books", types: [] }]);
  });

  it("tries it, shows what was sent, and sends it again", async () => {
    const calls = show([books]);
    expect(await screen.findByText("Works")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Try it: Books" }));
    expect(await screen.findByText(/It arrived. The answer was 200/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "What was sent: Books" }));
    const list = await screen.findByRole("list", { name: "Sent to Books" });
    expect(within(list).getByText("Did not arrive")).toBeVisible();
    expect(within(list).getByText(/It answered 500/)).toHaveTextContent("Tried 10 times");
    expect(within(list).getByText("out of coffee")).toBeInTheDocument();
    fireEvent.click(within(list).getByText("Send again"));
    await waitFor(() => expect(calls.map(([c]) => c)).toContain("again"));
    fireEvent.click(screen.getByLabelText("Only what did not arrive"));
    await waitFor(() =>
      expect(calls.at(-1)).toMatchObject(["list", { onlyFailed: true, page: 0 }]),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Older" }));
    await waitFor(() => expect(calls.at(-1)).toMatchObject(["list", { page: 1 }]));
  });

  it("gives it another secret, and removes it", async () => {
    const calls = show([books]);
    fireEvent.click(await screen.findByRole("button", { name: "New secret…: Books" }));
    expect(screen.getByText(/For a day, we sign with both/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Make a new secret" }));
    expect(await screen.findByLabelText("Secret")).toHaveValue("whsec_new");
    fireEvent.click(screen.getByRole("button", { name: "Remove…: Books" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove Books" }));
    await waitFor(() => expect(calls.map(([c]) => c)).toEqual(["secret", "remove"]));
  });

  it("lets one go on that was stopped", async () => {
    const calls = show([create(HookSchema, { ...books, stop: HookStop.FAILED, stoppedAt: when })]);
    expect(await screen.findByText("Stopped: nothing arrived for five days")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Let it go on: Books" }));
    await waitFor(() => expect(calls.map(([c]) => c)).toEqual(["go on"]));
  });
});

describe("the words for them", () => {
  it("groups what can happen, and forgets nothing", () => {
    expect(grouped(types).map(([g, l]) => [g, l.map((t) => t.id)])).toEqual([
      ["Customers", ["customer.created"]],
      ["Bills and payments", ["bill.settled", "credit_note.issued"]],
      ["Others", ["new.thing"]],
    ]);
  });
  it("says how it is", () => {
    const is = (h: MessageInitShape<typeof HookSchema>) => howItIs(create(HookSchema, h)).text;
    expect(is({})).toBe("Not tried yet");
    expect(is({ workedAt: when })).toBe("Works");
    expect(is({ workedAt: when, failingSince: when })).toMatch(/^Fails since Dec 28, 2026/);
    expect(is({ failingSince: when, stop: HookStop.STAFF })).toBe("Stopped");
    expect(is({ stop: HookStop.GONE })).toBe("Stopped: it said that it is gone");
  });
});
