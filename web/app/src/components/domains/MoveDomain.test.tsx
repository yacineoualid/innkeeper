// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountState,
  AgainService,
  DomainFree,
  type FindRecordsRequest,
  FindRecordsResponseSchema,
  FoundDomainSchema,
  FoundDomainsSchema,
  HostingService,
  ListGoodsResponseSchema,
  type LookAtMoveRequest,
  MoneySchema,
  MovableDomainSchema,
  type OrderAgainRequest,
  type QuoteAgainRequest,
  QuoteAgainResponseSchema,
  SiteService,
  ZoneService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OrderDomain } from "./OrderDomain.tsx";

const euros = (units: bigint) => create(MoneySchema, { units, currency: "EUR", decimals: 2 });
const old = ["ns1.old.example", "ns2.old.example"];

const mx = { name: "@", type: "MX", ttl: 300, data: "10 mail.old.example." };
const blog = { name: "blog", type: "A", ttl: 300, data: "203.0.113.6" };

interface Site {
  id: string;
  name: string;
  domains?: { name: string }[];
}

function server({
  language = "en",
  at = {},
  finds = [{ records: [mx, blog] }],
  projects = [{ id: "p1", name: "annas" }],
  sites = [{ id: "s1", name: "main", domains: [{ name: "annas.example" }] }],
  leadsHere = true,
  refuse,
}: {
  language?: string;
  at?: MessageInitShape<typeof MovableDomainSchema>;
  finds?: (MessageInitShape<typeof FindRecordsResponseSchema> | ConnectError)[];
  projects?: { id: string; name: string }[];
  sites?: Site[];
  leadsHere?: boolean;
  refuse?: ConnectError;
} = {}) {
  const calls = {
    looked: [] as LookAtMoveRequest[],
    records: [] as FindRecordsRequest[],
    asked: [] as QuoteAgainRequest[],
    ordered: [] as OrderAgainRequest[],
  };
  const name = at.domain?.name ?? "tulips.com";
  const transport = createRouterTransport(({ service }) => {
    service(HostingService, {
      listAccounts: () => ({
        accounts: projects.map((p) => ({ ...p, customerId: "c1", state: AccountState.READY })),
      }),
    });
    service(SiteService, { listSites: (r) => ({ sites: r.projectId === "p1" ? sites : [] }) });
    service(ZoneService, {
      findRecords: (r) => {
        calls.records.push(r);
        const next = finds.length > 1 ? finds.shift() : finds[0];
        if (next instanceof ConnectError) throw next;
        return create(FindRecordsResponseSchema, next);
      },
    });
    service(AgainService, {
      listGoods: () =>
        create(ListGoodsResponseSchema, {
          shop: { host: "Ada Hosting", open: true, language, country: "DE" },
          domains: true,
          leadsHere,
          holder: {
            firstName: "Anna",
            lastName: "Müller",
            street: "Marktstr. 5a",
            postcode: "10115",
            city: "Berlin",
            country: "DE",
            email: "anna@example.com",
            phone: "+49 30 1234567",
          },
        }),
      findDomains: () => ({
        found: create(FoundDomainsSchema, {
          label: "tulips",
          domains: [
            { name, free: DomainFree.NO, canMove: true },
            { name: "tulips.es", free: DomainFree.NO },
          ],
        }),
      }),
      lookAtMove: (r) => {
        calls.looked.push(r);
        if (refuse) throw refuse;
        return {
          domain: create(MovableDomainSchema, {
            nameServers: old,
            ...at,
            domain: create(FoundDomainSchema, { name, priceId: "com", each: euros(1690n) }),
          }),
        };
      },
      quoteAgain: (r) => {
        calls.asked.push(r);
        return create(QuoteAgainResponseSchema, {
          quote: { button: "Order and pay", facts: ["Domain"], gross: euros(1690n) },
        });
      },
      orderAgain: (r) => {
        calls.ordered.push(r);
        return { token: "t".repeat(32), number: "B7K2-9QXM", invoiceId: "i1", paying: true };
      },
    });
  });
  return { calls, transport };
}

/** Finds the domain, and says that it is to move here. */
async function moves(s: ReturnType<typeof server>, button = /^Move it here: /) {
  const view = renderWithApi(<OrderDomain customerId="c1" pause={0} />, s.transport);
  const search = await screen.findByRole("textbox");
  fireEvent.change(search, { target: { value: "tulips" } });
  fireEvent.keyDown(search, { key: "Enter" });
  fireEvent.click(await screen.findByRole("button", { name: button }));
  return view;
}

const orderButton = () => screen.findByRole("button", { name: "Order and pay" });
const enter = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("moving a domain here", () => {
  it("brings its DNS along, and leaves its site where it is", async () => {
    const s = server();
    const { container } = await moves(s);
    expect(await screen.findByRole("heading", { name: "Move a domain here" })).toBeVisible();
    await orderButton();
    expect(await screen.findByText(/^2 records go along\./)).toBeVisible();
    expect(screen.getByText(/That year is added to what is left/)).toBeVisible();
    expect(screen.getByRole("radio", { name: /To the project annas/ })).toBeChecked();
    expect(screen.getByLabelText("Site that visitors see there")).toHaveDisplayValue(
      "None: its site stays where it is",
    );
    const table = screen.getByRole("table", { name: "Records that go along", hidden: true });
    expect(
      within(table)
        .getAllByRole("row", { hidden: true })
        .map((r) => r.textContent),
    ).toEqual(["NameTypeValue", "@MX10 mail.old.example.", "blogA203.0.113.6"]);
    await expectAccessible(container);

    // Without the code, nothing is ordered.
    fireEvent.click(await orderButton());
    expect(
      await screen.findByText("Enter the code that you got from its present provider."),
    ).toBeVisible();
    expect(s.calls.ordered).toHaveLength(0);
    enter("Code for moving", " sEcr3t ");
    fireEvent.click(await orderButton());
    expect(await screen.findByText("Thank you for your order")).toBeVisible();
    const wish = s.calls.ordered[0]?.wish;
    expect(wish).toMatchObject({
      name: "tulips.com",
      move: true,
      code: "sEcr3t",
      projectId: "p1",
      siteId: "",
      nameServers: [],
    });
    expect(wish?.records.map((r) => r.name)).toEqual(["@", "blog"]);
    expect(wish?.holder?.lastName).toBe("Müller");
    expect(s.calls.looked[0]).toMatchObject({ customerId: "c1", name: "tulips.com" });
    expect(s.calls.records[0]).toMatchObject({ projectId: "p1", domain: "tulips.com" });
    // The price is asked for without the code.
    expect(s.calls.asked[0]?.wish).toMatchObject({ name: "tulips.com", move: true, code: "" });
  });

  it("goes on with the site that has it already", async () => {
    const s = server({
      sites: [
        { id: "s1", name: "main", domains: [{ name: "annas.example" }] },
        { id: "s2", name: "shop", domains: [{ name: "tulips.com" }] },
      ],
    });
    await moves(s);
    await screen.findByText(/^2 records go along\./);
    const site = screen.getByLabelText("Site that visitors see there");
    await waitFor(() => expect(site).toHaveDisplayValue("shop (tulips.com)"));
    fireEvent.change(site, { target: { value: "s1" } });
    enter("Code for moving", "x");
    fireEvent.click(await orderButton());
    await waitFor(() => expect(s.calls.ordered[0]?.wish?.siteId).toBe("s1"));
  });

  it("can go on leading where it leads", async () => {
    const s = server();
    await moves(s);
    fireEvent.click(await screen.findByRole("radio", { name: /Where it leads now/ }));
    const servers = screen.getByLabelText("Name servers");
    expect(servers).toHaveValue(old.join("\n"));
    expect(screen.queryByText(/records go along/)).toBeNull();
    enter("Code for moving", "x");
    enter("Name servers", "ns1.old.example");
    fireEvent.click(await orderButton());
    expect(await screen.findByText("Enter at least two name servers.")).toBeVisible();
    enter("Name servers", old.join("\n"));
    fireEvent.click(await orderButton());
    await waitFor(() => expect(s.calls.ordered).toHaveLength(1));
    expect(s.calls.ordered[0]?.wish).toMatchObject({ projectId: "", nameServers: old });
    expect(s.calls.ordered[0]?.wish?.records).toEqual([]);
  });

  it("has to, if its DNS is signed elsewhere, or if there is no place here", async () => {
    const signed = server({ at: { signed: true } });
    const view = await moves(signed);
    expect(await screen.findByText(/as its DNS is signed there \(DNSSEC\)/)).toBeVisible();
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.getByLabelText("Name servers")).toHaveValue(old.join("\n"));
    expect(signed.calls.records).toHaveLength(0);
    view.unmount();
    // One that leads here already is signed here.
    const ours = await moves(server({ at: { signed: true, leadsHere: true } }));
    expect(await screen.findByRole("radio", { name: /To the project annas/ })).toBeChecked();
    ours.unmount();
    for (const none of [server({ projects: [] }), server({ leadsHere: false })]) {
      const { unmount } = await moves(none);
      expect(await screen.findByText(/Only who looks after the domain changes/)).toBeVisible();
      expect(screen.queryByRole("radio")).toBeNull();
      unmount();
    }
  });

  it("keeps the DNS that a project has already", async () => {
    const s = server({
      at: { projectId: "p2", leadsHere: true },
      projects: [
        { id: "p1", name: "annas" },
        { id: "p2", name: "tulips" },
      ],
    });
    await moves(s);
    expect(await screen.findByText(/That project has its DNS already/)).toBeVisible();
    expect(screen.getByRole("radio", { name: /To the project tulips/ })).toBeChecked();
    expect(screen.queryByLabelText("Project")).toBeNull();
    enter("Code for moving", "x");
    fireEvent.click(await orderButton());
    await waitFor(() => expect(s.calls.ordered[0]?.wish?.projectId).toBe("p2"));
    expect(s.calls.records).toHaveLength(0);
  });

  it("does not go on without its records, and says what is missing", async () => {
    const s = server({
      finds: [
        new ConnectError("the registry does not answer", Code.Unavailable),
        { records: [], leftOut: ["HINFO record"], incomplete: true },
      ],
    });
    const { container } = await moves(s);
    expect(await screen.findByText("Its records could not be read")).toBeVisible();
    enter("Code for moving", "x");
    fireEvent.click(await orderButton());
    expect(s.calls.ordered).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText(/^We found no records\./)).toBeVisible();
    expect(screen.getByText("HINFO record.")).toBeVisible();
    expect(screen.getByText(/did not answer everything/)).toBeVisible();
    expect(screen.queryByRole("table", { hidden: true })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(await orderButton());
    await waitFor(() => expect(s.calls.ordered).toHaveLength(1));
  });

  it("says why one cannot come, and has another one chosen", async () => {
    const s = server({
      refuse: new ConnectError("tulips.com is with us already", Code.FailedPrecondition),
    });
    await moves(s);
    expect(await screen.findByText("Tulips.com is with us already.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Choose another name" }));
    expect(await screen.findByLabelText("The name that you want")).toBeVisible();
  });

  it("speaks German, and promises no year where the registry decides", async () => {
    const s = server({ language: "de", at: { domain: { name: "tulips.de" } } });
    const { container } = await moves(s, /^Hierher umziehen: /);
    expect(
      await screen.findByRole("heading", { name: "Eine Domain hierher umziehen" }),
    ).toBeVisible();
    expect(await screen.findByText(/^2 Einträge kommen mit\./)).toBeVisible();
    expect(screen.getByText(/Die Vergabestelle entscheidet, ob der Rest/)).toBeVisible();
    expect(screen.queryByText(/kommt zu dem dazu/)).toBeNull();
    await expectAccessible(container);
  });

  it("is offered only where an ending allows it", async () => {
    renderWithApi(<OrderDomain customerId="c1" pause={0} />, server().transport);
    const search = await screen.findByRole("textbox");
    fireEvent.change(search, { target: { value: "tulips" } });
    fireEvent.keyDown(search, { key: "Enter" });
    await screen.findByRole("list");
    expect(screen.getAllByRole("button", { name: /^Move it here: / })).toHaveLength(1);
  });
});
