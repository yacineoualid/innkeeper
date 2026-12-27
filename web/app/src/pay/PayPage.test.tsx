// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import { PayService, PayState, ReadPayPageResponseSchema } from "@innkeeper/api";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { expectAccessible } from "../components/test-utils.tsx";
import { PayPage } from "./PayPage.tsx";
import type { StripeError } from "./stripe.ts";

const checkout = {
  service: "stripe",
  script: "https://stripe.example/stripe.js",
  key: "pk_live_1",
  amount: 1190n,
  currency: "eur",
};

function server(first: PayState = PayState.OPEN, language = "en", trial = false) {
  const now = create(ReadPayPageResponseSchema, {
    state: first,
    host: "Ada Hosting",
    number: "INV-4",
    owed: { units: 1190n, currency: "EUR", decimals: 2 },
    language,
    trial,
    checkout: first === PayState.OPEN ? checkout : undefined,
    movingSince: first === PayState.MOVING ? timestampFromMs(Date.UTC(2027, 0, 4)) : undefined,
  });
  const calls = { started: [] as (bigint | undefined)[], finished: 0 };
  const after = { state: PayState.SETTLED, trialPaid: false, from: 1, sum: true };
  const client = createClient(
    PayService,
    createRouterTransport(({ service }) =>
      service(PayService, {
        readPayPage: (req) => {
          if (req.token !== "t") throw new ConnectError("no bill", Code.NotFound);
          return now;
        },
        startPaying: (req) => {
          calls.started.push(req.owed?.units);
          if (!after.sum)
            throw new ConnectError("another sum is owed by now", Code.FailedPrecondition);
          return { forBrowser: "pi_1_secret_2" };
        },
        finishPaying: () => {
          calls.finished++;
          if (calls.finished >= after.from) now.state = after.state;
          return { state: now.state, trialPaid: after.trialPaid };
        },
      }),
    ),
  );
  return { client, calls, after };
}

/** What Stripe's program does on the page. */
function stripe(answers: { submit?: StripeError; confirm?: StripeError } = {}) {
  const seen = { elements: [] as Record<string, unknown>[], confirmed: [] as unknown[] };
  window.Stripe = vi.fn(() => ({
    elements: (options: Record<string, unknown>) => {
      seen.elements.push(options);
      return {
        create: () => ({
          mount: (at: HTMLElement) => {
            at.textContent = "Card number";
          },
          unmount: () => {},
          on: (event: string, then: (e: object) => void) => {
            if (event === "ready") queueMicrotask(() => then({}));
          },
        }),
        submit: async () => ({ error: answers.submit }),
      };
    },
    confirmPayment: async (options: { clientSecret: string }) => {
      seen.confirmed.push(options.clientSecret);
      return { error: answers.confirm };
    },
  }));
  // jsdom loads no scripts: say that it did.
  const append = document.head.append.bind(document.head);
  vi.spyOn(document.head, "append").mockImplementation((...nodes) => {
    append(...nodes);
    for (const n of nodes)
      if (n instanceof HTMLScriptElement) queueMicrotask(() => n.onload?.(new Event("load")));
  });
  return seen;
}

const show = (client: ReturnType<typeof server>["client"], back = false, token = "t") =>
  render(
    <StrictMode>
      <PayPage token={token} back={back} client={client} again={1} />
    </StrictMode>,
  );

afterEach(() => {
  vi.restoreAllMocks();
  delete window.Stripe;
});

describe("PayPage", () => {
  it("pays a bill, and says so", async () => {
    const seen = stripe();
    const { client, calls } = server();
    const { container } = show(client);
    expect(await screen.findByRole("heading", { name: "Pay bill INV-4" })).toBeInTheDocument();
    expect(screen.getByText("€11.90 to Ada Hosting")).toBeInTheDocument();
    const button = await screen.findByRole("button", { name: "Pay €11.90" });
    expect(document.title).toBe("Pay bill INV-4 – Ada Hosting");
    await expectAccessible(container);
    expect(seen.elements.at(-1)).toMatchObject({ mode: "payment", amount: 1190, currency: "eur" });
    fireEvent.click(button);
    expect(await screen.findByText("Bill INV-4 of Ada Hosting is paid.")).toBeInTheDocument();
    expect(calls.started).toEqual([1190n]);
    expect(seen.confirmed).toEqual(["pi_1_secret_2"]);
  });

  it("asks nobody before the fields are filled in", async () => {
    stripe({ submit: { message: "incomplete" } });
    const { client, calls } = server();
    show(client);
    fireEvent.click(await screen.findByRole("button", { name: "Pay €11.90" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Pay €11.90" })).toBeEnabled());
    expect(calls.started).toEqual([]);
  });

  it("says why the bank refused, and lets them try again", async () => {
    stripe({ confirm: { message: "Your card has insufficient funds." } });
    const { client, calls, after } = server();
    after.state = PayState.OPEN;
    show(client);
    const button = await screen.findByRole("button", { name: "Pay €11.90" });
    fireEvent.click(button);
    expect(await screen.findByText("Your card has insufficient funds.")).toBeInTheDocument();
    await waitFor(() => expect(calls.finished).toBe(1));
    await waitFor(() => expect(button).toBeEnabled());
  });

  it("says that another sum is owed by now", async () => {
    stripe();
    const { client, after } = server();
    after.sum = false;
    show(client);
    fireEvent.click(await screen.findByRole("button", { name: "Pay €11.90" }));
    expect(await screen.findByText(/another sum is owed by now/i)).toBeInTheDocument();
  });

  it("waits for the answer after somebody comes back from their bank", async () => {
    stripe();
    const { client, calls, after } = server();
    after.from = 3;
    show(client, true);
    expect(await screen.findByText("Bill INV-4 of Ada Hosting is paid.")).toBeInTheDocument();
    expect(calls.finished).toBe(3);
  });

  it("does not wait for ever", async () => {
    stripe();
    const { client, after } = server();
    after.state = PayState.OPEN;
    show(client, true);
    expect(await screen.findByText(/It was not paid/)).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Pay €11.90" })).toBeInTheDocument();
  });

  it("speaks the language of the bill, also of what is on its way", async () => {
    const { client } = server(PayState.MOVING, "de");
    const { container } = show(client);
    expect(await screen.findByText(/^Seit dem 4. Januar 2027/)).toBeInTheDocument();
    expect(document.documentElement.lang).toBe("de");
    await expectAccessible(container);
  });

  it("says that no real money moves", async () => {
    stripe();
    const { client, after } = server(PayState.OPEN, "en", true);
    Object.assign(after, { state: PayState.OPEN, trialPaid: true });
    show(client);
    expect(await screen.findByText(/no real money moves/)).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Pay €11.90" }));
    expect(await screen.findByText(/It was paid, without real money/)).toBeInTheDocument();
  });

  it("says what to do if it cannot be paid, or if there is no such bill", async () => {
    const { client } = server(PayState.CLOSED);
    show(client);
    expect(await screen.findByText(/cannot be paid here now/)).toBeInTheDocument();
    show(client, false, "other");
    expect(await screen.findByText("There is no such bill")).toBeInTheDocument();
  });
});
