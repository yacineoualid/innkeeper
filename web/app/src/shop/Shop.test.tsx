// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import {
  ConsentKind,
  DomainStep,
  FinishOrderResponseSchema,
  LimitKind,
  LimitSchema,
  NumberState,
  OpenAccountResponseSchema,
  OrderAccount,
  OrderState,
  Period,
  PlacedOrderSchema,
  type PlaceOrderRequest,
  type QuoteRequest,
  type QuoteResponse,
  QuoteResponseSchema,
  ReadShopfrontResponseSchema,
  ResellingSchema,
  ShopService,
  SiteBegins,
  SiteStep,
  TermsRole,
} from "@innkeeper/api";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { expectAccessible } from "../components/test-utils.tsx";
import type { StripeError } from "../pay/stripe.ts";
import { emptyBuyer, missingIn, priceKey } from "./buyer.ts";
import { DonePage } from "./DonePage.tsx";
import type { HelpClient } from "./HelpPages.tsx";
import type { NewsClient } from "./NewsPage.tsx";
import { OrderPage } from "./OrderPage.tsx";
import { ShopApp } from "./ShopApp.tsx";
import { lessMailAtFirst, shopWords, whatIsIn, whatResellersGet } from "./words.ts";

// Nobody asks for help pages or news here.
const noHelp = {} as HelpClient;
const noNews = {} as NewsClient;

const euros = (units: number) => ({ units: BigInt(units), currency: "EUR", decimals: 2 });

const front = create(ReadShopfrontResponseSchema, {
  host: "Ada Hosting",
  open: true,
  country: "DE",
  language: "en",
  nightlyCopies: true,
  foot: {
    host: "Ada Hosting",
    language: "en",
    shop: true,
    cancel: true,
    withdraw: true,
    report: true,
    helpPages: true,
    statusUrl: "https://status.example/",
    helpEmail: "help@ada.example",
    texts: [
      { role: TermsRole.TERMS, name: "Terms of service", versionId: "v1" },
      { role: TermsRole.PROVIDER, name: "Imprint", versionId: "v2" },
    ],
  },
  goods: [
    {
      productId: "p1",
      site: true,
      wordPress: true,
      name: "Small hosting",
      description: "For one site.",
      limits: [
        { kind: LimitKind.DISK_SPACE, most: 10n << 30n },
        { kind: LimitKind.SITES, most: 1n },
        { kind: LimitKind.DATABASES },
        { kind: LimitKind.MAILBOXES, most: 0n },
      ],
      offers: [
        {
          priceId: "month",
          period: Period.MONTH,
          each: euros(650),
          fee: euros(900),
          taxed: true,
        },
        { priceId: "year", period: Period.YEAR, each: euros(6500), byTheMonth: euros(542) },
      ],
    },
  ],
});

const quoteFor = (r: QuoteRequest): MessageInitShape<typeof QuoteResponseSchema> => {
  const year = r.priceId === "year";
  const half = r.voucher.toUpperCase() === "HALF";
  const gross = year ? 6500 : half ? 1225 : 1550;
  return {
    facts: ["Small hosting: For one site.", `To pay now: ${gross}.`],
    consents: [
      { kind: ConsentKind.TERMS, text: "I agree to: Terms of service." },
      ...(r.buyer?.firm ? [] : [{ kind: ConsentKind.BEGIN, text: "Please begin at once." }]),
    ],
    button: "Order with obligation to pay",
    lines: [{ description: "Small hosting", price: euros(gross) }],
    gross: euros(gross),
    tax: euros(247),
    voucher: half ? "HALF" : "",
    voucherProblem: r.voucher && !half ? "there is no such voucher" : "",
    checkout: {
      service: "stripe",
      script: "https://stripe.example/stripe.js",
      key: "pk_live_1",
      amount: BigInt(gross),
      currency: "eur",
    },
    keepText: "I allow it.",
    transfer: true,
    texts: [{ role: TermsRole.TERMS, name: "Terms of service", versionId: "v1" }],
  };
};

/** A control plane that keeps what it was asked. */
function server(
  change: (q: QuoteResponse, r: QuoteRequest) => void = () => {},
  orders: MessageInitShape<typeof PlacedOrderSchema>[] = [{ state: OrderState.ACCEPTED }],
) {
  const calls = { quotes: [] as QuoteRequest[], placed: [] as PlaceOrderRequest[], finished: 0 };
  const refuse: { place?: ConnectError; front?: ConnectError; cancel?: ConnectError } = {};
  const now = { front };
  const client = createClient(
    ShopService,
    createRouterTransport(({ service }) =>
      service(ShopService, {
        readShopfront: () => {
          if (refuse.front) throw refuse.front;
          return now.front;
        },
        readShopText: (r) => {
          if (r.versionId !== "v1") throw new ConnectError("no text", Code.NotFound);
          return { name: "Terms of service", body: "# Be kind\n\n- always", language: "en" };
        },
        quote: (r) => {
          calls.quotes.push(r);
          const q = create(QuoteResponseSchema, quoteFor(r));
          change(q, r);
          return q;
        },
        placeOrder: (r) => {
          calls.placed.push(r);
          if (refuse.place) throw refuse.place;
          return {
            token: `t${calls.placed.length}`,
            forBrowser: r.transfer ? "" : "pi_1_secret_2",
          };
        },
        cancelOrder: () => {
          if (refuse.cancel) throw refuse.cancel;
          return {
            order: {
              number: "B7K2-9QXM",
              host: "Ada Hosting",
              hostEmail: "hello@ada.example",
              state: OrderState.REFUSED,
            },
          };
        },
        finishOrder: (r) => {
          if (r.token === "none") throw new ConnectError("no order", Code.NotFound);
          const order = orders[Math.min(calls.finished++, orders.length - 1)];
          return create(FinishOrderResponseSchema, {
            order: create(PlacedOrderSchema, {
              number: "B7K2-9QXM",
              host: "Ada Hosting",
              productName: "Small hosting",
              gross: euros(1550),
              ...order,
            } as MessageInitShape<typeof PlacedOrderSchema>),
          });
        },
      }),
    ),
  );
  return { client, calls, refuse, now };
}

/** What Stripe's program does on the page. */
function stripe(answers: { submit?: StripeError; confirm?: StripeError } = {}) {
  const seen = {
    elements: [] as Record<string, unknown>[],
    updates: [] as Record<string, unknown>[],
    confirmed: [] as { clientSecret: string; confirmParams: { return_url: string } }[],
    ended: 0,
  };
  window.Stripe = vi.fn(() => ({
    elements: (options: Record<string, unknown>) => {
      seen.elements.push(options);
      return {
        create: () => ({
          mount: (at: HTMLElement) => {
            at.textContent = "Card number";
          },
          unmount: () => {
            seen.ended++;
          },
          on: (event: string, then: (e: object) => void) => {
            if (event === "ready") queueMicrotask(() => then({}));
          },
        }),
        submit: async () => ({ error: answers.submit }),
        update: (change: Record<string, unknown>) => seen.updates.push(change),
      };
    },
    confirmPayment: async (options: never) => {
      seen.confirmed.push(options);
      return { error: answers.confirm };
    },
    confirmSetup: async () => ({}),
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

function order(s: ReturnType<typeof server>, given: { period?: string; voucher?: string } = {}) {
  const left: string[] = [];
  const page = render(
    <StrictMode>
      <OrderPage
        client={s.client}
        front={front}
        productId="p1"
        period={given.period ?? ""}
        voucher={given.voucher ?? ""}
        language="en"
        pause={1}
        leave={(url) => left.push(url)}
      />
    </StrictMode>,
  );
  return { ...page, left };
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

function whoAnnaIs() {
  type("Email address", "anna@example.com");
  type("First and last name", "Anna Müller");
  type("Street and number", "Backstraße 2");
  type("Postcode", "80331");
  type("City", "München");
}

const button = () => screen.findByRole("button", { name: "Order with obligation to pay" });

beforeEach(() => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-GB"]);
});
afterEach(() => {
  vi.restoreAllMocks();
  history.replaceState(null, "", "/");
});

describe("the shop", () => {
  const app = (s: ReturnType<typeof server>, path: string, search = "") =>
    render(<ShopApp path={path} search={search} client={s.client} help={noHelp} news={noNews} />);

  it("shows what is on sale, with all that it costs", async () => {
    const { container } = app(server(), "/store");
    expect(await screen.findByRole("heading", { name: "Small hosting" })).toBeVisible();
    const item = within(screen.getAllByRole("listitem")[0] as HTMLElement);
    expect(item.getByText("10 GiB of space")).toBeVisible();
    expect(item.getByText("1 site")).toBeVisible();
    expect(item.getByText("Any number of databases")).toBeVisible();
    expect(item.queryByText(/mailbox/)).toBeNull();
    const price = (amount: string) => screen.getByText(amount).closest("p")?.textContent;
    expect(price("€6.50")).toBe("€6.50 a month Tax is in it · and €9.00 once at the beginning");
    const go = () => screen.getByRole("link", { name: "Order Small hosting" });
    expect(go()).toHaveAttribute("href", "/store/order/p1?language=en&period=month");
    fireEvent.click(screen.getByRole("radio", { name: "By the year" }));
    expect(price("€65.00")).toBe("€65.00 a year that is €5.42 a month");
    expect(go()).toHaveAttribute("href", "/store/order/p1?language=en&period=year");
    // Only what is so for each site stands there: nobody can bring one here.
    const all = screen.getByRole("heading", { name: "With each website" }).closest("section");
    expect(
      within(all as HTMLElement)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual([
      "Always encrypted Each name gets its certificate",
      "WordPress, if you like Installed, and ready to write in",
      "A copy each night You can go back by yourself",
    ]);
    const foot = within(screen.getByRole("contentinfo"));
    expect(foot.getAllByRole("link").map((a) => a.textContent)).toEqual([
      "Imprint",
      "Terms of service",
      "Cancel a contract",
      "Withdraw from contract here",
      "Report something",
      "help@ada.example",
    ]);
    const ways = within(screen.getByRole("navigation", { name: "Menu" }));
    expect(ways.getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual([
      "/store/help?language=en",
      "https://status.example/",
      "/sign-in",
    ]);
    expect(document.title).toBe("A place for your website – Ada Hosting");
    await expectAccessible(container);
  });

  it("is in the language of the browser, of the address, or of a click", async () => {
    vi.spyOn(navigator, "languages", "get").mockReturnValue(["de-AT", "en"]);
    const first = app(server(), "/store");
    expect(
      await screen.findByRole("heading", { name: "Ein Platz für Ihre Website" }),
    ).toBeVisible();
    expect(document.documentElement.lang).toBe("de");
    first.unmount();
    app(server(), "/store", "?language=en");
    expect(await screen.findByRole("heading", { name: "A place for your website" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Deutsch" }));
    expect(
      await screen.findByRole("heading", { name: "Ein Platz für Ihre Website" }),
    ).toBeVisible();
    expect(location.search).toBe("?language=de");
  });

  it("says when it is closed, when only the staff see it, and when nobody answers", async () => {
    const s = server();
    s.now.front = create(ReadShopfrontResponseSchema, {
      host: "Ada Hosting",
      foot: { host: "Ada Hosting", cancel: true },
    });
    const closed = app(s, "/store/order/p1");
    expect(await screen.findByRole("heading", { name: "This shop is closed" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Cancel a contract" })).toBeVisible();
    closed.unmount();
    // At the address of a reseller, the host sells nothing.
    s.now.front = create(ReadShopfrontResponseSchema, {
      host: "Studio Rosa",
      none: true,
      foot: { host: "Studio Rosa", report: true },
    });
    const none = app(s, "/store");
    expect(await screen.findByRole("heading", { name: "There is no shop here" })).toBeVisible();
    expect(screen.queryByRole("link", { name: "Cancel a contract" })).toBeNull();
    expect(screen.getByRole("link", { name: "Report something" })).toBeVisible();
    none.unmount();
    s.now.front = create(ReadShopfrontResponseSchema, { ...front, staffOnly: true });
    const staff = app(s, "/store");
    expect(await screen.findByText(/^The shop is closed, and only you see it/)).toBeVisible();
    staff.unmount();
    s.refuse.front = new ConnectError("it broke", Code.Internal);
    app(s, "/store");
    expect(await screen.findByText("It broke.")).toBeVisible();
    s.refuse.front = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("heading", { name: "Small hosting" })).toBeVisible();
  });

  it("shows the host's texts, and says what is not there", async () => {
    const text = app(server(), "/store/text/v1");
    expect(await screen.findByRole("heading", { name: "Terms of service" })).toBeVisible();
    expect(screen.getByText("Be kind")).toBeVisible();
    text.unmount();
    const none = app(server(), "/store/text/v9");
    expect(await screen.findByText("There is nothing at this address")).toBeVisible();
    none.unmount();
    app(server(), "/store/order/gone");
    expect(await screen.findByText(/^This is not on sale any more/)).toBeVisible();
  });
});

describe("an order", () => {
  it("is paid with a card", async () => {
    const seen = stripe();
    const s = server();
    const { container, left } = order(s);
    const go = await button();
    // All that the law wants is right above the button, and nothing in between.
    const facts = screen.getByRole("list", { name: "Your order" });
    expect(facts.nextElementSibling).toBe(go);
    expect(
      within(facts)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual(["Small hosting: For one site.", "To pay now: 1550."]);
    // Nobody sets a tick beforehand.
    for (const box of screen.getAllByRole("checkbox")) expect(box).not.toBeChecked();
    await expectAccessible(container);
    whoAnnaIs();
    fireEvent.click(screen.getByLabelText("I agree to: Terms of service."));
    fireEvent.click(screen.getByLabelText("Please begin at once."));
    fireEvent.click(go);
    await waitFor(() => expect(left).toEqual(["/store/done/t1?language=en"]));
    expect(s.calls.placed[0]).toMatchObject({
      what: {
        priceId: "month",
        language: "en",
        buyer: {
          name: "Anna Müller",
          email: "anna@example.com",
          firm: false,
          address: { lines: ["Backstraße 2"], postcode: "80331", city: "München", country: "DE" },
        },
      },
      gross: { units: 1550n },
      facts: ["Small hosting: For one site.", "To pay now: 1550."],
      transfer: false,
      keepText: "I allow it.",
      token: "",
      begins: SiteBegins.WORD_PRESS,
      domain: "",
    });
    expect(s.calls.placed[0]?.consents).toHaveLength(2);
    expect(seen.elements.at(-1)).toMatchObject({
      mode: "payment",
      amount: 1550,
      setupFutureUsage: "off_session",
    });
    expect(seen.confirmed[0]).toMatchObject({
      clientSecret: "pi_1_secret_2",
      confirmParams: { return_url: "http://localhost:3000/store/done/t1?language=en" },
    });
  });

  it("begins the site as they want", async () => {
    stripe();
    const s = server();
    const { left } = order(s);
    await button();
    whoAnnaIs();
    for (const box of [/^I agree to/, /^Please begin/]) fireEvent.click(screen.getByLabelText(box));
    fireEvent.click(screen.getByRole("radio", { name: "Empty" }));
    type("Your domain, if you have one", "my bakery");
    fireEvent.click(await button());
    expect(await screen.findByText(/^Enter a domain such as example.com/)).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
    type("Your domain, if you have one", " annas-bakery.example ");
    fireEvent.click(await button());
    await waitFor(() => expect(left).toHaveLength(1));
    expect(s.calls.placed[0]).toMatchObject({
      begins: SiteBegins.EMPTY,
      domain: "annas-bakery.example",
    });
  });

  it("lets somebody bring the website that they have, where the host does", async () => {
    stripe();
    const goods = front.goods[0];
    if (!goods) throw new Error("nothing is on sale");
    const s = server();
    const left: string[] = [];
    const page = (change: object) =>
      render(
        <OrderPage
          client={s.client}
          front={create(ReadShopfrontResponseSchema, {
            ...front,
            goods: [{ ...goods, ...change }],
          })}
          productId="p1"
          period=""
          voucher=""
          language="en"
          pause={1}
          leave={(url) => left.push(url)}
        />,
      );
    const without = page({ wordPress: false });
    await button();
    expect(screen.queryByRole("radio", { name: "With the website that I have" })).toBeNull();
    without.unmount();
    // Without WordPress, there are still two ways.
    page({ wordPress: false, bring: true });
    await button();
    expect(screen.queryByRole("radio", { name: "With WordPress" })).toBeNull();
    expect(screen.getByRole("radio", { name: "Empty" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "With the website that I have" }));
    whoAnnaIs();
    for (const box of [/^I agree to/, /^Please begin/]) fireEvent.click(screen.getByLabelText(box));
    fireEvent.click(await button());
    await waitFor(() => expect(left).toHaveLength(1));
    expect(s.calls.placed[0]).toMatchObject({ begins: SiteBegins.BRING });
  });

  it("asks nothing about a site where there is none, or no WordPress", async () => {
    stripe();
    const goods = front.goods[0];
    if (!goods) throw new Error("nothing is on sale");
    const s = server();
    const page = (change: object) =>
      render(
        <OrderPage
          client={s.client}
          front={create(ReadShopfrontResponseSchema, {
            ...front,
            goods: [{ ...goods, ...change }],
          })}
          productId="p1"
          period=""
          voucher=""
          language="en"
          pause={1}
          leave={() => {}}
        />,
      );
    const without = page({ wordPress: false });
    expect(await screen.findByLabelText("Your domain, if you have one")).toBeVisible();
    expect(screen.queryByRole("radio", { name: "With WordPress" })).toBeNull();
    without.unmount();
    page({ site: false, wordPress: false });
    await button();
    expect(screen.queryByLabelText("Your domain, if you have one")).toBeNull();
  });

  it("asks for what is missing before anything is ordered", async () => {
    stripe();
    const s = server();
    order(s);
    fireEvent.click(await button());
    expect(await screen.findByText(/^Something is missing/)).toBeVisible();
    expect(screen.getByLabelText("Email address")).toHaveAccessibleDescription(
      /Enter this: Email address/,
    );
    await waitFor(() => expect(screen.getByLabelText("Email address")).toHaveFocus());
    expect(screen.getByLabelText("Please begin at once.")).toBeInvalid();
    whoAnnaIs();
    type("Email address", "anna at example");
    expect(screen.getByLabelText("Email address")).toHaveAccessibleDescription(
      /This is no email address/,
    );
    fireEvent.click(await button());
    expect(s.calls.placed).toHaveLength(0);
  });

  it("goes on with the same order after a card was refused", async () => {
    const answers: { confirm?: StripeError } = { confirm: { message: "Your card was declined." } };
    stripe(answers);
    const s = server();
    const { left } = order(s);
    await button();
    whoAnnaIs();
    for (const box of [/^I agree to/, /^Please begin/]) fireEvent.click(screen.getByLabelText(box));
    fireEvent.click(await button());
    expect(await screen.findByText("Your card was declined.")).toBeVisible();
    // The host hears why.
    await waitFor(() => expect(s.calls.finished).toBe(1));
    expect(left).toEqual([]);
    answers.confirm = undefined;
    fireEvent.click(await button());
    await waitFor(() => expect(left).toHaveLength(1));
    expect(s.calls.placed.map((p) => p.token)).toEqual(["", "t1"]);
  });

  it("shows another price without emptying the card's fields", async () => {
    const seen = stripe();
    const s = server();
    order(s, { period: "year" });
    expect(await screen.findByText("To pay now: 6500.")).toBeVisible();
    await waitFor(() => expect(seen.elements.length).toBeGreaterThan(0));
    const [made, ended] = [seen.elements.length, seen.ended];
    fireEvent.click(screen.getByRole("radio", { name: "By the month" }));
    expect(await screen.findByText("To pay now: 1550.")).toBeVisible();
    await waitFor(() => expect(seen.updates.at(-1)).toEqual({ amount: 1550, currency: "eur" }));
    expect([seen.elements.length, seen.ended]).toEqual([made, ended]);
  });

  it("takes a voucher, from the link or by hand", async () => {
    stripe();
    const linked = order(server(), { voucher: "HALF" });
    expect(await screen.findByText("The voucher HALF holds.")).toBeVisible();
    expect(screen.getByText("To pay now: 1225.")).toBeVisible();
    linked.unmount();
    const s = server();
    order(s);
    await button();
    fireEvent.click(screen.getByRole("button", { name: "I have a voucher" }));
    type("Voucher", "nix");
    fireEvent.keyDown(screen.getByLabelText("Voucher"), { key: "Enter" });
    expect(await screen.findByText("There is no such voucher.")).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
    type("Voucher", "half");
    fireEvent.click(screen.getByRole("button", { name: "Use it" }));
    expect(await screen.findByText("To pay now: 1225.")).toBeVisible();
    fireEvent.click(await screen.findByRole("button", { name: "Take it away" }));
    expect(await screen.findByText("To pay now: 1550.")).toBeVisible();
  });

  it("is for a firm, by transfer", async () => {
    stripe();
    const s = server((q, r) => {
      if (r.buyer?.taxNumber) q.numberState = NumberState.BAD;
    });
    const { left } = order(s);
    await button();
    fireEvent.click(screen.getByLabelText("I order for a firm"));
    await waitFor(() => expect(screen.queryByLabelText("Please begin at once.")).toBeNull());
    type("Legal name of the firm", "Bert GmbH");
    type("VAT number", "DE1");
    expect(await screen.findByText(/^The tax office does not know this number/)).toBeVisible();
    type("Email address", "bert@example.com");
    type("Street and number", "Weg 1");
    type("Postcode", "10115");
    type("City", "Berlin");
    fireEvent.click(screen.getByLabelText(/^I agree to/));
    fireEvent.click(screen.getByRole("radio", { name: "Bank transfer" }));
    fireEvent.click(await button());
    await waitFor(() => expect(left).toHaveLength(1));
    expect(s.calls.placed[0]).toMatchObject({
      transfer: true,
      keepText: "",
      what: { buyer: { firm: true, name: "Bert GmbH", taxNumber: "DE1" } },
    });
  });

  it("takes a tick away if its words change", async () => {
    stripe();
    const s = server((q, r) => {
      const terms = q.consents[0];
      if (terms && r.priceId === "year") terms.text = "I agree to: Other terms.";
    });
    order(s);
    await button();
    fireEvent.click(screen.getByLabelText("I agree to: Terms of service."));
    fireEvent.click(screen.getByRole("radio", { name: "By the year" }));
    expect(await screen.findByLabelText("I agree to: Other terms.")).not.toBeChecked();
  });

  it("asks for the price again if something has changed since", async () => {
    stripe();
    const s = server();
    s.refuse.place = new ConnectError("something has changed", Code.Aborted);
    const { left } = order(s);
    await button();
    whoAnnaIs();
    for (const box of [/^I agree to/, /^Please begin/]) fireEvent.click(screen.getByLabelText(box));
    const before = s.calls.quotes.length;
    fireEvent.click(await button());
    expect(await screen.findByText("Something has changed.")).toBeVisible();
    await waitFor(() => expect(s.calls.quotes.length).toBeGreaterThan(before));
    expect(left).toEqual([]);
  });

  it("does not order at a price that is being worked out", async () => {
    stripe();
    const s = server();
    order(s);
    await button();
    whoAnnaIs();
    for (const box of [/^I agree to/, /^Please begin/]) fireEvent.click(screen.getByLabelText(box));
    fireEvent.click(screen.getByRole("radio", { name: "By the year" }));
    fireEvent.click(screen.getByRole("button", { name: "Order with obligation to pay" }));
    expect(await screen.findByText(shopWords.en.otherPrice)).toBeVisible();
    expect(await screen.findByText("To pay now: 6500.")).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
  });

  it("waits for the address if it decides about the tax", async () => {
    stripe();
    const s = server((q, r) => {
      q.plusTax = r.buyer?.address?.country === "US" && !r.buyer.address.postcode;
    });
    order(s);
    await button();
    type("Country", "US");
    expect(await screen.findByText("plus sales tax")).toBeInTheDocument();
    expect(screen.getByLabelText("State or province")).toBeVisible();
    whoAnnaIs();
    type("State or province", "TX");
    await waitFor(() => expect(screen.queryByText("plus sales tax")).toBeNull());
    expect(s.calls.quotes.at(-1)?.buyer?.address?.region).toBe("TX");
  });
});

describe("what decides about the price", () => {
  const anna = { ...emptyBuyer("DE"), email: "a@example.com", name: "Anna" };
  it("is not the name, and the email only with a voucher", () => {
    expect(priceKey({ ...anna, name: "Bert" }, "")).toBe(priceKey(anna, ""));
    expect(priceKey({ ...anna, email: "b@example.com" }, "")).toBe(priceKey(anna, ""));
    expect(priceKey({ ...anna, email: "b@example.com" }, "X")).not.toBe(priceKey(anna, "X"));
    expect(priceKey({ ...anna, postcode: "1" }, "")).toBe(priceKey(anna, ""));
    const carol = { ...anna, country: "US" };
    expect(priceKey({ ...carol, postcode: "1" }, "")).not.toBe(priceKey(carol, ""));
    expect(priceKey({ ...anna, firm: true }, "")).not.toBe(priceKey(anna, ""));
  });
  it("some countries have no postcode, and the USA have states", () => {
    const w = shopWords.en;
    expect(missingIn(emptyBuyer("DE"), w).postcode).toBeTruthy();
    expect(missingIn(emptyBuyer("HK"), w).postcode).toBeUndefined();
    expect(missingIn(emptyBuyer("US"), w).region).toBeTruthy();
    expect(missingIn(emptyBuyer("CA"), w).region).toBeUndefined();
  });
});

describe("after an order", () => {
  const done = (s: ReturnType<typeof server>, back = false, token = "t1") =>
    render(
      <StrictMode>
        <DonePage client={s.client} token={token} language="en" back={back} again={1} />
      </StrictMode>,
    );

  it.each([
    [OrderState.ACCEPTED, "Thank you for your order"],
    [OrderState.MOVING, "Your payment is on its way"],
    [OrderState.LAPSED, "This order is over"],
    [OrderState.ODD, "We are looking at your payment"],
    [OrderState.REVIEW, "Your order has arrived"],
    [OrderState.REFUSED, "This order is over"],
  ])("says how it is in state %s", async (state, title) => {
    const { container } = done(server(undefined, [{ state }]));
    expect(await screen.findByRole("heading", { name: title })).toBeVisible();
    expect(screen.getByText("Order B7K2-9QXM")).toBeVisible();
    await expectAccessible(container);
  });

  it("tells a new reseller where their customers are", async () => {
    done(server(undefined, [{ state: OrderState.WAITING, reselling: true }]));
    expect(await screen.findByRole("heading")).toBeVisible();
    expect(screen.queryByText(/^You are a reseller now/)).toBeNull();
    cleanup();
    done(server(undefined, [{ state: OrderState.ACCEPTED, reselling: true }]));
    expect(
      await screen.findByText(/^You are a reseller now\. .* under Customers\.$/),
    ).toBeVisible();
  });

  it("asks again until it is paid", async () => {
    const s = server(undefined, [
      { state: OrderState.OPEN },
      { state: OrderState.OPEN },
      { state: OrderState.ACCEPTED },
    ]);
    done(s, true);
    expect(await screen.findByRole("heading", { name: "Thank you for your order" })).toBeVisible();
    expect(s.calls.finished).toBe(3);
  });

  it("lets them cancel an order at which nobody has looked yet", async () => {
    const s = server(undefined, [{ state: OrderState.REVIEW, hostEmail: "hello@ada.example" }]);
    done(s);
    expect(await screen.findByText(/^Somebody at Ada Hosting looks at it/)).toBeVisible();
    expect(screen.getByText("If you have a question, write to hello@ada.example.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Cancel the order" }));
    fireEvent.click(screen.getByRole("button", { name: "Keep it" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel the order" }));
    // It was accepted a moment ago.
    s.refuse.cancel = new ConnectError("this order is not waiting", Code.FailedPrecondition);
    fireEvent.click(screen.getByRole("button", { name: "Yes, cancel it" }));
    expect(await screen.findByText("This order is not waiting.")).toBeVisible();
    s.refuse.cancel = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Yes, cancel it" }));
    expect(await screen.findByRole("heading", { name: "This order is over" })).toBeVisible();
    expect(screen.getByText(/All of your money goes back/)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("says why it was not paid, and leads back", async () => {
    done(server(undefined, [{ state: OrderState.OPEN, refusal: "Your card was declined." }]), true);
    expect(await screen.findByText("Your card was declined.")).toBeVisible();
    expect(screen.getByRole("link", { name: "Back to the shop" })).toHaveAttribute(
      "href",
      "/store?language=en",
    );
  });

  it.each([
    [OrderAccount.THERE, "/panel/projects/p7/bring"],
    [OrderAccount.UNSPECIFIED, undefined],
  ])("leads to where they bring their website, with the account %s", async (account, href) => {
    const site = {
      begins: SiteBegins.BRING,
      step: SiteStep.READY,
      address: "https://calm-otter.sites.example.com",
      projectId: "p7",
    };
    const { container } = done(
      server(undefined, [{ state: OrderState.ACCEPTED, account, site }]),
      false,
    );
    expect(await screen.findByText("The place for your site is ready")).toBeVisible();
    expect(screen.getByText(/^Leave your domain as it is for now/)).toBeVisible();
    const link = screen.queryByRole("link", { name: "Bring your site here" });
    if (href) expect(link).toHaveAttribute("href", href);
    else expect(link).toBeNull();
    await expectAccessible(container);
  });

  it("shows how the site is made, until it is there", async () => {
    const at = (step: SiteStep, more: object = {}) => ({
      state: OrderState.ACCEPTED,
      site: { begins: SiteBegins.WORD_PRESS, step, domain: "annas.example", ...more },
    });
    const s = server(undefined, [
      at(SiteStep.PROJECT),
      at(SiteStep.APP),
      at(SiteStep.APP, { late: true }),
      at(SiteStep.READY, {
        address: "https://calm-otter.sites.example.com",
        records: [{ name: "annas.example", type: "A", value: "192.0.2.10" }],
      }),
    ]);
    const steps = () =>
      within(screen.getByRole("region", { name: "Your site is being made" }))
        .getAllByRole("listitem")
        .map((l) => l.textContent);
    const { container } = render(
      <DonePage client={s.client} token="t1" language="en" back={false} again={60} />,
    );
    expect(
      await screen.findByRole("heading", { name: "Thank you. It is being made" }),
    ).toBeVisible();
    expect(steps()).toEqual([
      "Done: Your order is accepted",
      "Now: Your place on the server",
      "To come: Your site",
      "To come: WordPress",
      "To come: The certificate, and a first visit",
    ]);
    await waitFor(() => expect(steps()[3]).toBe("Now: WordPress"));
    expect(steps()[2]).toBe("Done: Your site");
    expect(await screen.findByText(/^This takes longer than usual/)).toBeVisible();
    const open = await screen.findByRole("link", { name: "Open your site" });
    expect(open).toHaveAttribute("href", "https://calm-otter.sites.example.com");
    expect(screen.getByText(/^WordPress is in it already/)).toBeVisible();
    expect(screen.getByText(/^To have it at annas.example/)).toBeVisible();
    expect(screen.getByText("annas.example A 192.0.2.10")).toBeVisible();
    expect(screen.getByText(/move WordPress to the domain/)).toBeVisible();
    await expectAccessible(container);
    // Nothing more to ask.
    const asked = s.calls.finished;
    await new Promise((r) => setTimeout(r, 150));
    expect(s.calls.finished).toBe(asked);
  });

  it("shows how a domain is registered, and what became of it", async () => {
    const at = (step: DomainStep, more: object = {}) => ({
      state: OrderState.ACCEPTED,
      again: true,
      registers: { name: "tulips.de", step, ...more },
    });
    const s = server(undefined, [
      at(DomainStep.DNS),
      at(DomainStep.REGISTRY),
      at(DomainStep.SITE, { late: true }),
      at(DomainStep.READY, { proofOpen: true, leftOut: "this plan has no room" }),
    ]);
    const steps = () =>
      within(screen.getByRole("region", { name: "Your domain is being registered" }))
        .getAllByRole("listitem")
        .map((l) => l.textContent);
    const { container } = render(
      <DonePage client={s.client} token="t1" language="en" back={false} again={60} />,
    );
    expect(await screen.findByText("Your domain is being registered")).toBeVisible();
    expect(steps()).toEqual([
      "Now: Its DNS is made",
      "To come: The registry writes it down as yours",
      "To come: It gets its records, and its site",
    ]);
    await waitFor(() => expect(steps()[1]).toBe("Now: The registry writes it down as yours"));
    expect(await screen.findByText(/^This takes longer than usual/)).toBeVisible();
    expect(await screen.findByRole("heading", { name: "tulips.de is yours" })).toBeVisible();
    expect(screen.getByText("The site did not get it: this plan has no room.")).toBeVisible();
    expect(screen.getByRole("link", { name: "Go to your panel" })).toHaveAttribute(
      "href",
      "/panel",
    );
    expect(screen.getByText(/^Look for an email of the registrar/)).toBeVisible();
    await expectAccessible(container);
    const asked = s.calls.finished;
    await new Promise((r) => setTimeout(r, 150));
    expect(s.calls.finished).toBe(asked);
  });

  it("says that a new WordPress goes to the domain by itself", async () => {
    const both = (more: object): MessageInitShape<typeof PlacedOrderSchema> => ({
      state: OrderState.ACCEPTED,
      site: { begins: SiteBegins.WORD_PRESS, step: SiteStep.READY, address: "https://a.example" },
      registers: { name: "tulips.de", step: DomainStep.READY, ...more },
    });
    const { unmount } = done(server(undefined, [both({})]), false);
    expect(await screen.findByText(/^WordPress moves there by itself/)).toBeVisible();
    // Both of what they ordered are named.
    expect(screen.getByText(/^Small hosting, tulips.de, €15.50$/)).toBeVisible();
    unmount();
    done(server(undefined, [both({ leftOut: "no room" })]), false);
    expect(await screen.findByText("The site did not get it: no room.")).toBeVisible();
    expect(screen.queryByText(/^WordPress moves there by itself/)).toBeNull();
  });

  it("says how a domain moves here, and what it needs", async () => {
    const at = (step: DomainStep, more: object = {}) => ({
      state: OrderState.ACCEPTED,
      again: true,
      registers: {
        name: "tulips.de",
        step,
        moves: true,
        customerId: "c1",
        domainId: "d1",
        ...more,
      },
    });
    const first = done(
      server(undefined, [at(DomainStep.REGISTRY, { waitsForHolder: true })]),
      false,
    );
    const part = within(await screen.findByRole("region", { name: "Your domain moves to us" }));
    expect(part.getAllByRole("listitem")[1]).toHaveTextContent(
      "Now: Its registry and its present provider let it go",
    );
    expect(part.getByText(/^Some registries take minutes for this/)).toBeVisible();
    expect(part.getByText(/^The registrar has written to the holder/)).toBeVisible();
    expect(part.queryByRole("link")).toBeNull();
    first.unmount();
    const second = done(server(undefined, [at(DomainStep.REGISTRY, { needsThem: true })]), false);
    expect(
      await screen.findByText("It cannot move yet, and needs something from you."),
    ).toBeVisible();
    expect(screen.getByRole("link", { name: "Go to the domain" })).toHaveAttribute(
      "href",
      "/panel/domains/c1/d1",
    );
    expect(screen.queryByText(/^Some registries take minutes/)).toBeNull();
    await expectAccessible(second.container);
    second.unmount();
    const third = done(server(undefined, [at(DomainStep.READY)]), false);
    expect(await screen.findByRole("heading", { name: "tulips.de is here" })).toBeVisible();
    third.unmount();
    done(server(undefined, [at(DomainStep.LOST)]), false);
    expect(
      await screen.findByRole("heading", { name: "tulips.de did not move to us" }),
    ).toBeVisible();
    expect(screen.getByText(/^It is with its present provider as before/)).toBeVisible();
  });

  it("says how a domain comes back that ran out, and that it did not", async () => {
    const at = (step: DomainStep, more: object = {}) => ({
      state: OrderState.ACCEPTED,
      again: true,
      registers: { name: "tulips.de", step, back: true, ...more },
    });
    const first = done(server(undefined, [at(DomainStep.REGISTRY)]), false);
    const title = "tulips.de comes back once this is paid";
    const part = within(await screen.findByRole("region", { name: title }));
    expect(part.getByText(/^That usually takes some minutes then/)).toBeVisible();
    // Nothing is made for it, so there are no steps.
    expect(part.queryByRole("list")).toBeNull();
    first.unmount();
    const second = done(server(undefined, [at(DomainStep.READY)]), false);
    expect(await screen.findByRole("heading", { name: "tulips.de is yours" })).toBeVisible();
    second.unmount();
    done(server(undefined, [at(DomainStep.LOST)]), false);
    const lost = "tulips.de could not be had back";
    expect(await screen.findByRole("heading", { name: lost })).toBeVisible();
    expect(screen.getByText(/^This order has ended with that/)).toBeVisible();
  });

  it("says that somebody else was faster", async () => {
    done(
      server(undefined, [
        {
          state: OrderState.ACCEPTED,
          registers: { name: "tulips.de", step: DomainStep.LOST, proofOpen: true },
        },
      ]),
      false,
    );
    expect(
      await screen.findByRole("heading", { name: "tulips.de could not be registered" }),
    ).toBeVisible();
    expect(screen.getByText(/What you paid for it goes back to you/)).toBeVisible();
    expect(screen.queryByText(/^Look for an email/)).toBeNull();
  });

  it("says what shows whose the domain is, if it led here before", async () => {
    const s = server(undefined, [
      {
        state: OrderState.ACCEPTED,
        site: {
          begins: SiteBegins.EMPTY,
          step: SiteStep.READY,
          domain: "annas.example",
          address: "https://calm-otter.sites.example.com",
          records: [
            { name: "_innkeeper.annas.example", type: "TXT", value: "aword" },
            { name: "annas.example", type: "A", value: "192.0.2.10" },
          ],
        },
      },
    ]);
    render(<DonePage client={s.client} token="t1" language="de" back={false} again={60} />);
    expect(await screen.findByText("_innkeeper.annas.example TXT aword")).toBeVisible();
    expect(screen.getByText(/^Der erste zeigt uns, dass die Domain Ihnen gehört/)).toBeVisible();
  });

  it("keeps what it knows while the server does not answer, and asks less often after a minute", async () => {
    let refuse = false;
    const s = server(undefined, [
      { state: OrderState.ACCEPTED, site: { begins: SiteBegins.EMPTY, step: SiteStep.SITE } },
    ]);
    const finish = s.client.finishOrder;
    s.client.finishOrder = async (...a) => {
      const answer = await finish(...a);
      if (refuse) throw new ConnectError("too many requests", Code.ResourceExhausted);
      return answer;
    };
    vi.useFakeTimers();
    try {
      const page = render(
        <DonePage client={s.client} token="t1" language="en" back={false} again={100} />,
      );
      await vi.advanceTimersByTimeAsync(4000);
      expect(s.calls.finished).toBe(41);
      await vi.advanceTimersByTimeAsync(3000);
      expect(s.calls.finished).toBe(51);
      refuse = true;
      await vi.advanceTimersByTimeAsync(300);
      expect(s.calls.finished).toBe(52);
      expect(screen.getByRole("region", { name: "Your site is being made" })).toBeVisible();
      await vi.advanceTimersByTimeAsync(900);
      expect(s.calls.finished).toBe(52);
      refuse = false;
      await vi.advanceTimersByTimeAsync(100);
      expect(s.calls.finished).toBe(53);
      expect(screen.getByRole("region", { name: "Your site is being made" })).toBeVisible();
      expect(screen.queryByText(/too many/)).toBeNull();
      page.unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops asking when the page is left, and says if the domain is not there", async () => {
    const s = server(undefined, [
      { state: OrderState.ACCEPTED, site: { begins: SiteBegins.EMPTY, step: SiteStep.SITE } },
    ]);
    const page = done(s);
    expect(await screen.findByRole("region", { name: "Your site is being made" })).toBeVisible();
    expect(screen.queryByText("WordPress")).toBeNull();
    page.unmount();
    const asked = s.calls.finished;
    await new Promise((r) => setTimeout(r, 50));
    expect(s.calls.finished).toBeLessThanOrEqual(asked + 1);
    const leftOut = done(
      server(undefined, [
        {
          state: OrderState.ACCEPTED,
          site: {
            begins: SiteBegins.EMPTY,
            step: SiteStep.READY,
            address: "https://calm-otter.sites.example.com",
            domain: "annas.example",
            domainLeftOut: true,
          },
        },
      ]),
    );
    expect(await screen.findByText(/^annas.example could not be added/)).toBeVisible();
    leftOut.unmount();
    done(
      server(undefined, [
        {
          state: OrderState.ACCEPTED,
          site: {
            begins: SiteBegins.EMPTY,
            step: SiteStep.READY,
            address: "https://calm-otter.sites.example.com",
            domain: "berts.example",
            records: [{ name: "berts.example", type: "A", value: "192.0.2.10" }],
          },
        },
      ]),
    );
    expect(await screen.findByText(/Then it answers there, too/)).toBeVisible();
    expect(screen.getByText(/^It has a page that says that it is new/)).toBeVisible();
  });

  it("leads to the account, which is made on another page", async () => {
    const s = server(undefined, [
      { state: OrderState.ACCEPTED, language: "de", account: OrderAccount.OFFERED },
    ]);
    let refuse = true;
    s.client.openAccount = async (r) => {
      if (refuse)
        throw new ConnectError("der Link steht in unserer E-Mail", Code.FailedPrecondition);
      return create(OpenAccountResponseSchema, { url: `/invite#token=of-${r.token}` });
    };
    const left: string[] = [];
    const { container } = render(
      <DonePage
        client={s.client}
        token="t1"
        language="de"
        back={false}
        leave={(url) => left.push(url)}
      />,
    );
    const open = await screen.findByRole("button", { name: "Zugang einrichten" });
    expect(screen.getByText(/^Sie melden sich mit einem Passkey an/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(open);
    expect(await screen.findByText(/^Der Link steht in unserer E-Mail/)).toBeVisible();
    expect(left).toEqual([]);
    refuse = false;
    fireEvent.click(open);
    await waitFor(() => expect(left).toEqual(["/invite#token=of-t1"]));
  });

  it("leads to the panel once somebody has made the account, and says nothing if there is none", async () => {
    const page = done(
      server(undefined, [{ state: OrderState.ACCEPTED, account: OrderAccount.THERE }]),
    );
    expect(await screen.findByRole("link", { name: "Go to your panel" })).toHaveAttribute(
      "href",
      "/panel",
    );
    page.unmount();
    // Whoever ordered in the panel gets no way in by email.
    const known = done(
      server(undefined, [{ state: OrderState.ACCEPTED, account: OrderAccount.THERE, again: true }]),
    );
    expect(
      await screen.findByText("It is accepted. The confirmation and your bill come by email."),
    ).toBeVisible();
    known.unmount();
    done(server(undefined, [{ state: OrderState.ACCEPTED }]));
    expect(await screen.findByRole("heading", { name: "Thank you for your order" })).toBeVisible();
    expect(screen.queryByRole("region", { name: "Your panel" })).toBeNull();
  });

  it("says where a transfer goes", async () => {
    done(
      server(undefined, [
        {
          state: OrderState.WAITING,
          bank: { holder: "Ada", number: "DE89370400440532013000" },
          reference: "RF40INV0001",
          payBy: timestampFromMs(Date.UTC(2027, 0, 18, 12)),
          code: { size: 1, dark: new Uint8Array([128]) },
        },
      ]),
    );
    expect(await screen.findByText("DE89 3704 0044 0532 0130 00")).toBeVisible();
    expect(screen.getByText("RF40INV0001")).toBeVisible();
    expect(screen.getByText("18 January 2027")).toBeVisible();
    expect(screen.getByRole("img", { name: /scan this/ })).toBeVisible();
  });

  it("says when there is no such order", async () => {
    done(server(), false, "none");
    expect(await screen.findByText("There is nothing at this address")).toBeVisible();
  });
});

it("says in both languages what is in it", () => {
  const limits = front.goods[0]?.limits ?? [];
  expect(whatIsIn("de", limits)).toEqual([
    "10 GiB Speicherplatz",
    "1 Website",
    "Beliebig viele Datenbanken",
  ]);
  expect(whatIsIn("de", [])).toEqual([]);
});

it("says in both languages what a reseller gets", () => {
  const largest = front.goods[0]?.limits ?? [];
  const ten = create(ResellingSchema, {
    customers: 10,
    projects: 1,
    diskBytes: 100n << 30n,
    ownBrand: true,
    largest,
  });
  expect(whatResellersGet("en", ten)).toEqual([
    "10 customers of your own",
    "1 project for them",
    "100 GiB of space for all together",
    "The largest project: 10 GiB of space, 1 site, any number of databases",
    "Your customers know the panel by your name",
  ]);
  expect(whatResellersGet("de", create(ResellingSchema, { customers: 1 }))).toEqual([
    "1 eigener Kunde",
    "Beliebig viele Projekte für sie",
    "Speicherplatz ohne Grenze",
  ]);
});

it("says that new customers send less mail, where they do", () => {
  const plan = (boxes?: bigint, recipients?: bigint) => [
    create(LimitSchema, { kind: LimitKind.MAILBOXES, most: boxes }),
    create(LimitSchema, { kind: LimitKind.MAIL_RECIPIENTS, most: recipients }),
  ];
  expect(lessMailAtFirst(plan(5n, 500n))).toBe(true);
  expect(lessMailAtFirst(plan())).toBe(true);
  expect(lessMailAtFirst(plan(5n, 100n))).toBe(false);
  expect(lessMailAtFirst(plan(0n))).toBe(false);
  expect(lessMailAtFirst([])).toBe(false);
});
