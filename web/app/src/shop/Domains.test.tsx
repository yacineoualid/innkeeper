// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import {
  ConsentKind,
  DomainFree,
  DomainQuestion,
  type FindNamesRequest,
  FoundDomainsSchema,
  Period,
  type PlaceOrderRequest,
  type QuoteRequest,
  QuoteResponseSchema,
  type ReadShopfrontResponse,
  ReadShopfrontResponseSchema,
  ShopService,
} from "@innkeeper/api";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { expectAccessible } from "../components/test-utils.tsx";
import { FrontPage } from "./FrontPage.tsx";
import type { HelpClient } from "./HelpPages.tsx";
import type { NewsClient } from "./NewsPage.tsx";
import { OrderPage } from "./OrderPage.tsx";
import { ShopApp } from "./ShopApp.tsx";

// Nobody asks for help pages or news here.
const noHelp = {} as HelpClient;
const noNews = {} as NewsClient;

const euros = (units: number) => ({ units: BigInt(units), currency: "EUR", decimals: 2 });

const goods = [
  {
    productId: "p1",
    name: "Small hosting",
    site: true,
    offers: [{ priceId: "month", period: Period.MONTH, each: euros(650) }],
  },
  {
    productId: "p2",
    name: "Large hosting",
    site: true,
    wordPress: true,
    offers: [{ priceId: "large", period: Period.MONTH, each: euros(1650) }],
  },
  {
    productId: "p3",
    name: "An hour of help",
    offers: [{ priceId: "hour", period: Period.ONCE, each: euros(9000) }],
  },
];

const shop = (more: MessageInitShape<typeof ReadShopfrontResponseSchema> = {}) =>
  create(ReadShopfrontResponseSchema, {
    host: "Ada Hosting",
    open: true,
    country: "DE",
    language: "en",
    domains: true,
    foot: { host: "Ada Hosting", shop: true, domains: true },
    goods,
    ...more,
  } as MessageInitShape<typeof ReadShopfrontResponseSchema>);

function server(front: ReadShopfrontResponse = shop(), asks: DomainQuestion[] = []) {
  const calls = {
    found: [] as FindNamesRequest[],
    quotes: [] as QuoteRequest[],
    placed: [] as PlaceOrderRequest[],
    about: [] as string[],
  };
  const client = createClient(
    ShopService,
    createRouterTransport(({ service }) =>
      service(ShopService, {
        readShopfront: () => front,
        findNames: (r) => {
          calls.found.push(r);
          return {
            found: create(FoundDomainsSchema, {
              label: "tulips",
              domains: [
                { name: "tulips.com", free: DomainFree.NO },
                { name: "tulips.de", free: DomainFree.YES, each: euros(890) },
              ],
            }),
          };
        },
        suggestNames: (r) => {
          calls.about.push(`${r.about} (${r.language})`);
          if (calls.about.length === 1)
            throw new ConnectError("we have no ideas right now", Code.Unavailable);
          if (calls.about.length === 2) return {};
          return {
            domains: [{ name: "tulipworld.de", free: DomainFree.YES, each: euros(890) }],
          };
        },
        listDomainPrices: () => ({
          prices: [
            {
              ending: "de",
              each: euros(890),
              back: euros(9900),
              registrar: "Openprovider (Hosting Concepts B.V.)",
              agreementUrl: "https://op.example/terms",
            },
            {
              ending: "com",
              each: euros(1690),
              registrar: "OpenSRS (Tucows Domains Inc.)",
              agreementUrl: "https://srs.example/terms",
            },
          ],
          rightsUrl: "https://icann.example/rights",
        }),
        quote: (r) => {
          calls.quotes.push(r);
          const name = r.wish?.name ?? "";
          const taken = name === "roses.de";
          const both = name !== "" && !taken;
          return create(QuoteResponseSchema, {
            facts: [
              "Small hosting",
              "It renews by itself.",
              ...(both ? [`Domain ${name}`, "It renews by itself."] : []),
              "To pay now.",
            ],
            domainName: both ? `Domain ${name}` : "",
            domainProblem: taken ? "somebody has roses.de already" : "",
            domainAsks: both ? asks : [],
            consents: both ? [{ kind: ConsentKind.DOMAIN, text: "As its holder I agree." }] : [],
            button: "Order with obligation to pay",
            lines: [{ description: "Small hosting", price: euros(650) }],
            gross: euros(both ? 1540 : 650),
            transfer: true,
          });
        },
        placeOrder: (r) => {
          calls.placed.push(r);
          return { token: "t1" };
        },
      }),
    ),
  );
  return { client, calls };
}

const type = (
  label: string | RegExp,
  value: string,
  at = screen as Pick<typeof screen, "getByLabelText">,
) => fireEvent.change(at.getByLabelText(label), { target: { value } });

function whoAnnaIs() {
  type("Email address", "anna@example.com");
  type("First and last name", "Anna Maria Müller");
  type("Street and number", "Backstraße 2");
  type("Postcode", "80331");
  type("City", "München");
}

beforeEach(() => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-GB"]);
});
afterEach(() => {
  vi.restoreAllMocks();
  history.replaceState(null, "", "/");
});

describe("the page about domains", () => {
  const app = (s: ReturnType<typeof server>, path: string) =>
    render(<ShopApp path={path} search="" client={s.client} help={noHelp} news={noNews} />);

  it("is linked from the list, where domains are sold", async () => {
    const view = app(server(), "/store");
    expect(await screen.findByRole("link", { name: "Domains" })).toHaveAttribute(
      "href",
      "/store/domains?language=en",
    );
    view.unmount();
    app(server(shop({ domains: false, foot: {} })), "/store");
    await screen.findByRole("heading", { name: "A place for your website" });
    expect(screen.queryByRole("link", { name: "Domains" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Is your name still free?" })).toBeNull();
  });

  it("is where a name leads that they look for on the first page", async () => {
    const left: string[] = [];
    const { container } = render(
      <FrontPage
        front={shop({ domainFrom: { units: 890n, currency: "EUR", decimals: 2 } })}
        language="en"
        leave={(url) => left.push(url)}
      />,
    );
    expect(screen.getByText(/^A domain of your own, from €8.90 a year/)).toBeVisible();
    type("The name that you want", "my bakery");
    fireEvent.click(screen.getByRole("button", { name: "Look" }));
    // The name is behind a #, which no browser sends.
    expect(left).toEqual(["/store/domains?language=en#name=my%20bakery"]);
    await expectAccessible(container);
    cleanup();
    // There, it is looked for at once.
    const s = server();
    history.replaceState(null, "", "/store/domains#name=tulips");
    app(s, "/store/domains");
    expect(await screen.findByRole("button", { name: "Choose: tulips.de" })).toBeVisible();
    expect(s.calls.found).toHaveLength(1);
    expect(screen.getByLabelText("The name that you want")).toHaveValue("tulips");
  });

  it("finds a name, and leads to an order without telling any log which", async () => {
    const s = server();
    const { container } = app(s, "/store/domains");
    type(
      await screen.findByText("The name that you want").then(() => "The name that you want"),
      "tulips",
    );
    fireEvent.keyDown(screen.getByLabelText("The name that you want"), { key: "Enter" });
    fireEvent.click(await screen.findByRole("button", { name: "Choose: tulips.de" }));
    expect(s.calls.found[0]).toMatchObject({ text: "tulips", language: "en" });
    const box = within(await screen.findByRole("region", { name: "tulips.de" }));
    expect(box.getByRole("heading", { name: /^tulips.de is free/ })).toHaveFocus();
    // What has no site cannot have a domain.
    expect(box.getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual([
      "/store/order/p1?language=en#domain=tulips.de",
      "/store/order/p2?language=en#domain=tulips.de",
    ]);
    const rows = screen.getAllByRole("row").map((r) => r.textContent);
    expect(rows).toEqual([
      "EndingA yearGetting it back",
      ".de€8.90€99.00",
      ".com€16.90Not possible here",
    ]);
    expect(screen.getByText(/^We register domains with Openprovider .*, OpenSRS/)).toBeVisible();
    expect(
      screen.getByRole("link", { name: "Your rights and duties as a holder" }),
    ).toHaveAttribute("href", "https://icann.example/rights");
    // ICANN wants to have on this page how somebody is warned (ADR-0053).
    expect(screen.getByText(/^We write to you by email: about a month before/)).toBeVisible();
    await expectAccessible(container);
  });

  it("has a language model think of names, for whoever has none", async () => {
    const s = server(shop({ nameIdeas: true }));
    const { container } = app(s, "/store/domains");
    fireEvent.click(await screen.findByRole("button", { name: "No name yet?" }));
    type("What your site is about", " a bakery ");
    const think = () => fireEvent.click(screen.getByRole("button", { name: "Think of names" }));
    think();
    expect(await screen.findByText("We have no ideas right now.")).toBeVisible();
    think();
    expect(await screen.findByText(/^Nothing that came to mind is free/)).toBeVisible();
    fireEvent.keyDown(screen.getByLabelText("What your site is about"), { key: "Enter" });
    const names = within(await screen.findByRole("list", { name: "Names that are free" }));
    expect(s.calls.about).toEqual(["a bakery (en)", "a bakery (en)", "a bakery (en)"]);
    expect(names.getByText("€8.90 a year")).toBeVisible();
    expect(screen.getByText(/^A language model has thought of these/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(names.getByRole("button", { name: "Choose: tulipworld.de" }));
    expect(await screen.findByRole("heading", { name: /^tulipworld.de is free/ })).toHaveFocus();
  });

  it("offers no names where the host has not turned that on", async () => {
    app(server(), "/store/domains");
    await screen.findByLabelText("The name that you want");
    expect(screen.queryByRole("button", { name: "No name yet?" })).toBeNull();
  });

  it("is not there where no domains are sold", async () => {
    app(server(shop({ domains: false })), "/store/domains");
    expect(
      await screen.findByRole("heading", { name: "There is nothing at this address" }),
    ).toBeVisible();
    expect(screen.queryByLabelText("The name that you want")).toBeNull();
  });

  it("goes on with the name that stands behind the #", async () => {
    history.replaceState(null, "", "/store/order/p1#domain=tulips.de");
    const s = server();
    app(s, "/store/order/p1");
    expect(await screen.findByText("tulips.de")).toBeVisible();
    await waitFor(() => expect(s.calls.quotes.at(-1)?.wish?.name).toBe("tulips.de"));
  });
});

describe("hosting with a domain", () => {
  function order(s: ReturnType<typeof server>, given: { domain?: string; product?: string } = {}) {
    const left: string[] = [];
    const page = render(
      <OrderPage
        client={s.client}
        front={shop()}
        productId={given.product ?? "p1"}
        period=""
        voucher=""
        domain={given.domain}
        language="en"
        pause={1}
        leave={(url) => left.push(url)}
      />,
    );
    return { ...page, left };
  }
  const button = () => screen.findByRole("button", { name: "Order with obligation to pay" });

  it("registers it for whoever orders, and asks only for what is missing", async () => {
    const s = server();
    const { container, left } = order(s);
    await button();
    expect(screen.getByRole("radio", { name: /^Decide that later/ })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: /^Register a new one/ }));
    fireEvent.click(await button());
    expect(await screen.findByText("Choose a name, or another of these.")).toBeVisible();
    type("The name that you want", "tulips");
    fireEvent.click(screen.getByRole("button", { name: "Look for it" }));
    fireEvent.click(await screen.findByRole("button", { name: "Choose: tulips.de" }));
    expect(screen.getByText(/, €8.90 a year/)).toBeVisible();
    whoAnnaIs();
    // The name on the bill is taken apart, and can be put right.
    expect(screen.getByLabelText("First name")).toHaveValue("Anna Maria");
    expect(screen.getByLabelText("Last name")).toHaveValue("Müller");
    expect(screen.getAllByLabelText("City")).toHaveLength(1);
    await waitFor(() => expect(s.calls.quotes.at(-1)?.wish?.name).toBe("tulips.de"));
    const facts = await screen.findByRole("list", { name: "Your order" });
    await waitFor(() => expect(facts).toHaveTextContent("Domain tulips.de"));
    expect(within(facts).getByText("Domain tulips.de")).toHaveClass("font-semibold");
    fireEvent.click(screen.getByRole("checkbox", { name: "As its holder I agree." }));
    fireEvent.click(await button());
    expect(await screen.findByText("Enter this: Telephone number")).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
    await expectAccessible(container);
    type("Telephone number", "+49 89 1234567");
    fireEvent.click(await button());
    await waitFor(() => expect(left).toEqual(["/store/done/t1?language=en"]));
    expect(s.calls.placed[0]).toMatchObject({
      domain: "",
      what: {
        wish: {
          name: "tulips.de",
          holder: {
            firstName: "Anna Maria",
            lastName: "Müller",
            firm: "",
            street: "Backstraße 2",
            city: "München",
            country: "DE",
            email: "anna@example.com",
            phone: "+49 89 1234567",
          },
        },
      },
    });
  });

  it("registers it for a firm, or for somebody else", async () => {
    const s = server(shop(), [DomainQuestion.EU_CITIZENSHIP]);
    order(s, { domain: "tulips.eu" });
    whoAnnaIs();
    fireEvent.click(screen.getByRole("checkbox", { name: /^I order for a firm|firm/ }));
    // A firm has somebody who answers for the domain.
    expect(screen.getByLabelText("First name")).toHaveValue("");
    await waitFor(() => expect(s.calls.quotes.at(-1)?.wish?.name).toBe("tulips.eu"));
    fireEvent.click(screen.getByRole("checkbox", { name: "It is for somebody else" }));
    const holder = within(
      screen
        .getByRole("heading", { name: "Whose the domain is" })
        .closest("section") as HTMLElement,
    );
    for (const [label, value] of [
      ["First name", "Bob"],
      ["Last name", "Baker"],
      ["Street and number", "Main Street 1"],
      ["Postcode", "10001"],
      ["City", "New York"],
      ["State or province", ""],
      ["Email address", "bob@example.com"],
      ["Telephone number", "+1 212 555 0100"],
    ] as const) {
      if (label === "State or province") {
        fireEvent.change(holder.getByLabelText("Country"), { target: { value: "US" } });
        type(label, "NY", holder);
      } else type(label, value, holder);
    }
    fireEvent.click(await screen.findByRole("checkbox", { name: "As its holder I agree." }));
    fireEvent.click(await button());
    const question = "Country of the EU of which the holder is a citizen";
    expect(await screen.findByText(`Enter this: ${question}`)).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
    fireEvent.change(screen.getByLabelText(question), { target: { value: "IE" } });
    fireEvent.click(await button());
    await waitFor(() => expect(s.calls.placed).toHaveLength(1));
    expect(s.calls.placed[0]?.what?.wish?.holder).toMatchObject({
      firm: "",
      firstName: "Bob",
      city: "New York",
      country: "US",
      answers: [{ question: DomainQuestion.EU_CITIZENSHIP, value: "IE" }],
    });
    expect(s.calls.placed[0]?.what?.buyer?.address?.city).toBe("München");
  });

  it("does not order a name that is gone, and takes one that they have", async () => {
    const s = server();
    const { left } = order(s, { domain: "roses.de", product: "p2" });
    expect(await screen.findByText("Somebody has roses.de already.")).toBeVisible();
    whoAnnaIs();
    type("Telephone number", "+49 89 1234567");
    fireEvent.click(await button());
    expect(await screen.findByText(/^Something is missing/)).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
    fireEvent.click(screen.getByRole("radio", { name: /^Use one that I have/ }));
    expect(screen.queryByLabelText("Telephone number")).toBeNull();
    fireEvent.click(await button());
    expect(
      await screen.findByText(/^Enter a domain such as example.com, or choose something else/),
    ).toBeVisible();
    expect(s.calls.placed).toHaveLength(0);
    type("The domain that you have", "annas.example");
    await waitFor(() => expect(s.calls.quotes.at(-1)?.wish).toBeUndefined());
    fireEvent.click(await button());
    await waitFor(() => expect(left).toHaveLength(1));
    expect(s.calls.placed[0]).toMatchObject({ domain: "annas.example" });
    expect(s.calls.placed[0]?.what?.wish).toBeUndefined();
  });

  it("asks as before where no domains are sold, and sends none of what was not chosen", async () => {
    const s = server();
    const { left } = order(s, { product: "p3", domain: "tulips.de" });
    whoAnnaIs();
    expect(screen.queryByRole("radio", { name: /^Register a new one/ })).toBeNull();
    fireEvent.click(await button());
    await waitFor(() => expect(left).toHaveLength(1));
    expect(s.calls.placed[0]?.what?.wish).toBeUndefined();
  });
});
