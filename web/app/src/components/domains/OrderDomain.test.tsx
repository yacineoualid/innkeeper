// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountState,
  AgainService,
  ConsentKind,
  DomainFree,
  DomainQuestion,
  type FindDomainsRequest,
  FoundDomainsSchema,
  HostingService,
  ListGoodsResponseSchema,
  type OrderAgainRequest,
  type QuoteAgainRequest,
  QuoteAgainResponseSchema,
  SiteService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OrderDomain } from "./OrderDomain.tsx";

const euros = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });

type Goods = MessageInitShape<typeof ListGoodsResponseSchema>;
type Finds = MessageInitShape<typeof FoundDomainsSchema>;

const goods = (
  language: string,
  more: { domains?: boolean; problem?: string; leadsHere?: boolean } = {},
): Goods => ({
  shop: { host: "Ada Hosting", open: true, language, country: "DE" },
  domains: true,
  leadsHere: true,
  holder: {
    firstName: "Anna",
    lastName: "Müller",
    street: "Marktstr. 5a",
    postcode: "10115",
    city: "Berlin",
    country: "DE",
    email: "anna@example.com",
  },
  ...more,
});

const tulips: Finds = {
  label: "tulips",
  domains: [
    { name: "tulips.com", free: DomainFree.NO, priceId: "com", each: euros(1690n) },
    { name: "tulips.de", free: DomainFree.YES, priceId: "de", each: euros(890n) },
    {
      name: "tulips.eu",
      free: DomainFree.YES,
      priceId: "eu",
      each: euros(990n),
      asks: [DomainQuestion.EU_CITIZENSHIP],
    },
  ],
  more: true,
};

const project = (id: string, name: string, more: object = {}) => ({
  id,
  name,
  customerId: "c1",
  state: AccountState.READY,
  ...more,
});

function server({
  language = "en",
  shop = goods(language),
  finds = [tulips],
  projects = [project("p1", "annas")],
  refuse = [],
  hidden = false,
}: {
  language?: string;
  shop?: Goods;
  finds?: (Finds | ConnectError)[];
  projects?: ReturnType<typeof project>[];
  refuse?: ConnectError[];
  hidden?: boolean;
} = {}) {
  const calls = {
    found: [] as FindDomainsRequest[],
    asked: [] as QuoteAgainRequest[],
    ordered: [] as OrderAgainRequest[],
  };
  const transport = createRouterTransport(({ service }) => {
    service(HostingService, {
      listAccounts: () => {
        if (hidden)
          throw new ConnectError("your role does not include this", Code.PermissionDenied);
        return { accounts: projects };
      },
    });
    service(SiteService, {
      listSites: (req) => ({
        sites:
          req.projectId === "p1"
            ? [
                { id: "s1", name: "main", domains: [{ name: "annas.example" }] },
                { id: "s2", name: "blog" },
              ]
            : [],
      }),
    });
    service(AgainService, {
      listGoods: () => create(ListGoodsResponseSchema, shop),
      findDomains: (req) => {
        calls.found.push(req);
        const next = finds.length > 1 ? finds.shift() : finds[0];
        if (next instanceof ConnectError) throw next;
        return { found: create(FoundDomainsSchema, next) };
      },
      quoteAgain: (req) => {
        calls.asked.push(req);
        return create(QuoteAgainResponseSchema, {
          quote: {
            button: language === "de" ? "Zahlungspflichtig bestellen" : "Order and pay",
            facts: [`Domain ${req.wish?.name}`, "It renews by itself."],
            consents: [
              {
                kind: ConsentKind.DOMAIN,
                text: "As the holder I agree to https://www.a.example/terms, and to https://b.example/x.pdf",
              },
            ],
            gross: euros(890n),
            tax: euros(142n),
          },
        });
      },
      orderAgain: (req) => {
        calls.ordered.push(req);
        const why = refuse.shift();
        if (why) throw why;
        return { token: "t".repeat(32), number: "B7K2-9QXM", invoiceId: "i1", paying: true };
      },
    });
  });
  return { calls, transport };
}

const show = (s: ReturnType<typeof server>) =>
  renderWithApi(<OrderDomain customerId="c1" pause={0} />, s.transport);

const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

async function looks(text: string, label = "The name that you want", button = "Look for it") {
  await screen.findByLabelText(label);
  type(label, text);
  fireEvent.click(screen.getByRole("button", { name: button }));
}

/** Finds a name, chooses it, and waits for its price. */
async function chooses(name: string) {
  await looks("tulips");
  fireEvent.click(await screen.findByRole("button", { name: `Choose: ${name}` }));
  await screen.findByRole("button", { name: "Order and pay" });
}

describe("finding a name", () => {
  it("says which ones are free, and what they cost", async () => {
    const s = server({
      finds: [
        tulips,
        {
          label: "tulips",
          domains: [
            { name: "tulips.io", free: DomainFree.PREMIUM },
            { name: "tulips.ch", free: DomainFree.UNSPECIFIED },
          ],
        },
      ],
    });
    const { container } = show(s);
    await looks("  tulips ");
    const list = await screen.findByRole("list", { name: "Names that you can look at" });
    const rows = () => within(list).getAllByRole("listitem");
    expect(rows().map((r) => r.textContent?.trim())).toEqual([
      "tulips.com Taken",
      "tulips.de Free €8.90 a year Choose",
      "tulips.eu Free €9.90 a year Choose",
    ]);
    expect(screen.getByRole("status")).toHaveTextContent("2 of 3 are free.");
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Show more endings" }));
    await waitFor(() => expect(rows()).toHaveLength(5));
    expect(rows()[3]).toHaveTextContent("tulips.io Costs more, not sold here");
    expect(rows()[4]).toHaveTextContent("tulips.ch No answer now");
    expect(screen.queryByRole("button", { name: "Show more endings" })).toBeNull();
    expect(s.calls.found.map((r) => [r.customerId, r.text, r.page])).toEqual([
      ["c1", "tulips", 0],
      ["c1", "tulips", 1],
    ]);
  });

  it("says what became of what they entered", async () => {
    show(
      server({
        finds: [
          { label: "" },
          { label: "mueller", changed: true, domains: tulips.domains },
          { label: "tulips", otherEnding: "xyz", domains: tulips.domains },
          new ConnectError("you looked for many names. Wait some seconds", Code.ResourceExhausted),
        ],
      }),
    );
    await looks("花");
    expect(await screen.findByText(/^Nothing of this can be in a name/)).toBeVisible();
    await looks("müller");
    expect(await screen.findByText(/So this is about “mueller”/)).toBeVisible();
    await looks("tulips.xyz");
    expect(await screen.findByText(".xyz is not on sale here. These are:")).toBeVisible();
    await looks("roses");
    expect(await screen.findByText(/^You looked for many names/)).toBeVisible();
    expect(screen.queryByRole("list")).toBeNull();
  });

  it("says when there are none, or why they cannot order", async () => {
    show(server({ shop: goods("en", { domains: false }) }));
    expect(await screen.findByText("There is nothing on sale now.")).toBeVisible();
    expect(screen.queryByLabelText("The name that you want")).toBeNull();
    show(server({ shop: goods("en", { problem: "pay your bills first" }) }));
    expect(await screen.findByText("Pay your bills first.")).toBeVisible();
  });
});

describe("ordering it", () => {
  it("goes to a site here, with what is known of the holder", async () => {
    const s = server({
      refuse: [new ConnectError("somebody has it already", Code.FailedPrecondition)],
    });
    const { container } = show(s);
    await chooses("tulips.de");
    expect(s.calls.asked[0]).toMatchObject({ priceId: "de", wish: { name: "tulips.de" } });
    expect(screen.getByRole("radio", { name: /^To the project annas/ })).toBeChecked();
    const site = screen.getByLabelText("Site that visitors see there");
    await waitFor(() => expect(site).toHaveValue("s1"));
    expect(
      within(site)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["main (annas.example)", "blog", "None yet"]);
    expect(screen.getByLabelText("First name")).toHaveValue("Anna");
    // What they agree to can be read with a click.
    expect(screen.getByRole("link", { name: "a.example" })).toHaveAttribute(
      "href",
      "https://www.a.example/terms",
    );
    expect(screen.getByRole("link", { name: "b.example" })).toHaveAttribute(
      "href",
      "https://b.example/x.pdf",
    );
    await expectAccessible(container);

    // The telephone number is all that is missing, and the tick.
    const button = screen.getByRole("button", { name: "Order and pay" });
    fireEvent.click(button);
    expect(await screen.findByText("Enter this: Telephone number")).toBeVisible();
    type("Telephone number", "030 1234567");
    expect(screen.getByText(/^Enter it with the code of the country/)).toBeVisible();
    type("Telephone number", "+49 30 1234567");
    fireEvent.click(button);
    expect(s.calls.ordered).toHaveLength(0);
    expect(screen.getByText(/^Something is missing/)).toBeVisible();
    fireEvent.click(screen.getByRole("checkbox", { name: /^As the holder/ }));
    expect(screen.queryByText(/^Something is missing/)).toBeNull();
    fireEvent.click(button);
    expect(await screen.findByText("Somebody has it already.")).toBeVisible();
    // The price is asked for again, and until it is there a click orders nothing.
    await waitFor(() => expect(s.calls.asked).toHaveLength(2));
    await waitFor(() => expect(container.querySelector("[aria-busy=true]")).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    expect(await screen.findByText("Thank you for your order")).toBeVisible();
    const [first, second] = s.calls.ordered;
    expect(second).toMatchObject({
      customerId: "c1",
      priceId: "de",
      facts: ["Domain tulips.de", "It renews by itself."],
      wish: {
        name: "tulips.de",
        projectId: "p1",
        siteId: "s1",
        nameServers: [],
        holder: {
          firstName: "Anna",
          firm: "",
          phone: "+49 30 1234567",
          country: "DE",
          answers: [],
        },
      },
    });
    // It was refused, so the second one is another order.
    expect(second?.key).not.toBe(first?.key);
    expect(screen.getByRole("link", { name: "See how it goes on" })).toHaveAttribute(
      "href",
      `/store/done/${"t".repeat(32)}?language=en`,
    );
    fireEvent.click(screen.getByRole("button", { name: "Order another domain" }));
    expect(await screen.findByLabelText("The name that you want")).toBeVisible();
  });

  it("goes to one of several projects, or to another place", async () => {
    const s = server({
      projects: [
        project("p0", "gone", { state: AccountState.REMOVING }),
        project("p9", "of others", { customerId: "c2" }),
        project("p8", "suspended", { suspension: { reason: "It sends spam." } }),
        project("p1", "annas"),
        project("p2", "shop"),
      ],
    });
    show(s);
    await chooses("tulips.de");
    const select = screen.getByLabelText("Project");
    expect(
      within(select)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["annas", "shop"]);
    await waitFor(() =>
      expect(screen.getByLabelText("Site that visitors see there")).toHaveValue("s1"),
    );
    fireEvent.change(select, { target: { value: "p2" } });
    await waitFor(() =>
      expect(screen.getByLabelText("Site that visitors see there")).toHaveValue(""),
    );
    fireEvent.click(screen.getByRole("radio", { name: /^To another place/ }));
    expect(screen.queryByLabelText("Project")).toBeNull();
    type("Name servers", "ns1.x.example");
    type("Telephone number", "+49 30 1234567");
    fireEvent.click(screen.getByRole("checkbox", { name: /^As the holder/ }));
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    expect(await screen.findByText("Enter at least two name servers.")).toBeVisible();
    type("Name servers", "ns1.x.example, \n ns2.x.example\n");
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    await screen.findByText("Thank you for your order");
    expect(s.calls.ordered).toHaveLength(1);
    expect(s.calls.ordered[0]?.wish).toMatchObject({
      projectId: "",
      siteId: "",
      nameServers: ["ns1.x.example", "ns2.x.example"],
    });
  });

  it("leads nowhere here if the host has no name servers", async () => {
    show(server({ shop: goods("en", { leadsHere: false }) }));
    await chooses("tulips.de");
    expect(screen.getByText(/^Domains cannot lead to your projects here yet/)).toBeVisible();
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.queryByLabelText("Site that visitors see there")).toBeNull();
    expect(screen.getByLabelText("Name servers")).toBeVisible();
  });

  it("sends nothing of what they changed their mind about", async () => {
    const s = server({ projects: [project("p1", "annas"), project("p2", "shop")] });
    show(s);
    await chooses("tulips.de");
    const site = () => screen.getByLabelText("Site that visitors see there");
    await waitFor(() => expect(site()).toHaveValue("s1"));
    fireEvent.change(site(), { target: { value: "" } });
    // "None" was about the first project as they saw it then.
    fireEvent.change(screen.getByLabelText("Project"), { target: { value: "p2" } });
    fireEvent.change(screen.getByLabelText("Project"), { target: { value: "p1" } });
    await waitFor(() => expect(site()).toHaveValue("s1"));
    fireEvent.change(site(), { target: { value: "s2" } });
    fireEvent.click(screen.getByRole("radio", { name: /^To another place/ }));
    type("Name servers", "ns1.x.example ns2.x.example");
    fireEvent.click(screen.getByRole("radio", { name: /^To a project of mine/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /^It is for a firm/ }));
    type("Firm or organization", "Annas Bakery");
    fireEvent.click(screen.getByRole("checkbox", { name: /^It is for a firm/ }));
    type("Telephone number", "+49 30 1234567");
    fireEvent.click(screen.getByRole("checkbox", { name: /^As the holder/ }));
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    await screen.findByText("Thank you for your order");
    expect(s.calls.ordered[0]?.wish).toMatchObject({
      projectId: "p1",
      siteId: "s2",
      nameServers: [],
      holder: { firm: "" },
    });
  });

  it("asks what an ending wants to know, and only of whom it asks that", async () => {
    const s = server({ hidden: true });
    const { container } = show(s);
    await chooses("tulips.eu");
    // Whoever only pays the bills sees no projects.
    expect(screen.getByText(/^You have no project here/)).toBeVisible();
    const question = "Country of the EU of which the holder is a citizen";
    expect(screen.queryByLabelText(question)).toBeNull();
    fireEvent.change(screen.getByLabelText("Country"), { target: { value: "US" } });
    expect(screen.getByLabelText("State or province")).toBeVisible();
    type("State or province", "NY");
    type("Telephone number", "+1 212 555 0100");
    type("Name servers", "ns1.x.example ns2.x.example");
    fireEvent.click(screen.getByRole("checkbox", { name: /^It is for a firm/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /^As the holder/ }));
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    expect(await screen.findByText(`Enter this: ${question}`)).toBeVisible();
    expect(screen.getByText("Enter this: Firm or organization")).toBeVisible();
    await expectAccessible(container);
    type("Firm or organization", "Annas Bakery Inc.");
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    expect(screen.getByText(/^Something is missing/)).toBeVisible();
    expect(s.calls.ordered).toHaveLength(0);
    fireEvent.change(screen.getByLabelText(question), { target: { value: "FR" } });
    fireEvent.click(screen.getByRole("button", { name: "Order and pay" }));
    await screen.findByText("Thank you for your order");
    expect(s.calls.ordered[0]?.wish?.holder).toMatchObject({
      firm: "Annas Bakery Inc.",
      region: "NY",
      country: "US",
      answers: [{ question: DomainQuestion.EU_CITIZENSHIP, value: "FR" }],
    });
  });

  it("is in the language of their bills", async () => {
    const s = server({ language: "de" });
    const { container } = show(s);
    await looks("tulips", "Der Name, den Sie möchten", "Suchen");
    expect(await screen.findByText("2 von 3 sind frei.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Auswählen: tulips.de" }));
    expect(await screen.findByText("Wem die Domain gehört")).toBeVisible();
    fireEvent.click(await screen.findByRole("button", { name: "Zahlungspflichtig bestellen" }));
    expect(await screen.findByText("Bitte ausfüllen: Telefonnummer")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Anderen Namen wählen" }));
    expect(await screen.findByLabelText("Der Name, den Sie möchten")).toBeVisible();
  });
});
