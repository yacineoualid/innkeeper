// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  CustomerService,
  type GiveUnsoldDomainRequest,
  ListUnsoldDomainsResponseSchema,
  RegistrarKind,
  SoldDomainService,
  type UnsoldDomainSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { UnsoldDomains } from "./UnsoldDomains.tsx";

type Fields = MessageInitShape<typeof UnsoldDomainSchema>;

const price = (id: string, units: bigint, currency = "EUR") => ({
  id,
  amount: { units, currency, decimals: 2 },
  taxIncluded: currency === "EUR",
});

const domain = (name: string, more: Fields = {}): Fields => ({
  registrarId: "r1",
  name,
  registrar: RegistrarKind.OPENSRS,
  endsAt: timestampFromMs(Date.UTC(2027, 8, 14, 12)),
  prices: [price("com", 1690n)],
  ...more,
});

function server(first: Fields[], more: { found?: Fields[]; looked?: boolean } = {}) {
  let all = first;
  const calls = { given: [] as GiveUnsoldDomainRequest[], looked: 0 };
  const now = { refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    service(CustomerService, {
      listCustomers: () => ({
        customers: [
          { id: "c1", name: "Annas Tulips" },
          { id: "c2", name: "Bens Bikes" },
        ],
      }),
    });
    service(SoldDomainService, {
      listUnsoldDomains: () =>
        create(ListUnsoldDomainsResponseSchema, {
          domains: all,
          lookedAt: more.looked === false ? undefined : timestampFromMs(Date.UTC(2027, 0, 4, 3)),
        } as MessageInitShape<typeof ListUnsoldDomainsResponseSchema>),
      lookForUnsoldDomains: () => {
        if (now.refuse) throw now.refuse;
        calls.looked++;
        all = more.found ?? all;
        return {};
      },
      saveUnsoldDomain: (r) => {
        if (now.refuse) throw now.refuse;
        all = all.map((d) => (d.name === r.name ? { ...d, own: r.own } : d)) as Fields[];
        return {};
      },
      giveUnsoldDomain: (r) => {
        calls.given.push(r);
        if (now.refuse) throw now.refuse;
        all = all.filter((d) => d.name !== r.name);
        return { id: "d9" };
      },
    });
  });
  return { transport, calls, now };
}

const show = (s: ReturnType<typeof server>, canManage = true) => {
  const onGiven = vi.fn(async () => {});
  const view = renderWithApi(
    <UnsoldDomains canManage={canManage} onGiven={onGiven} />,
    s.transport,
  );
  return { ...view, onGiven };
};

describe("domains that nobody has here", () => {
  it("lists them, and looks for them on demand", async () => {
    const s = server([], { looked: false, found: [domain("ada.com"), domain("bens.com")] });
    const { container } = show(s);
    expect(await screen.findByText("Nobody has looked yet.")).toBeVisible();
    expect(screen.queryByRole("list")).toBeNull();
    s.now.refuse = new ConnectError("OpenSRS does not answer now", Code.Unavailable);
    fireEvent.click(screen.getByRole("button", { name: "Look now" }));
    expect(await screen.findByText("OpenSRS does not answer now.")).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Look now" }));
    const list = await screen.findByRole("list", { name: "Domains that nobody has" });
    expect(within(list).getAllByRole("listitem")[0]).toHaveTextContent(
      "ada.comUntil September 14, 2027, at OpenSRS.",
    );
    expect(screen.queryByText("OpenSRS does not answer now.")).toBeNull();
    // Ten or fewer need no search.
    expect(screen.queryByRole("searchbox")).toBeNull();
    await expectAccessible(container);
  });

  it("says that there are none, once somebody has looked", async () => {
    show(server([]));
    expect(await screen.findByText(/^Looked on .* There are none\.$/)).toBeVisible();
  });

  it("gives one to the customer whose it seems to be", async () => {
    const s = server([domain("ada.com", { customerId: "c2", customerName: "Bens Bikes" })]);
    const { container, onGiven } = show(s);
    expect(await screen.findByText(/its name is in a project of Bens Bikes\.$/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Give to a customer…: ada.com" }));
    const form = screen.getByRole("form", { name: "Give ada.com to a customer" });
    await waitFor(() => expect(within(form).getByLabelText("Customer")).toHaveValue("c2"));
    expect(within(form).getByLabelText("Price")).toHaveDisplayValue("€16.90 a year, with tax");
    expect(form).toHaveTextContent("It counts as paid until September 14, 2027.");
    await expectAccessible(container);
    s.now.refuse = new ConnectError("ada.com is in the project x of Rosa", Code.FailedPrecondition);
    fireEvent.click(within(form).getByRole("button", { name: "Give it to them" }));
    expect(await screen.findByText("Ada.com is in the project x of Rosa.")).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(within(form).getByRole("button", { name: "Give it to them" }));
    expect(await screen.findByRole("link", { name: "Go to its page" })).toHaveAttribute(
      "href",
      "/panel/domains/c2/d9",
    );
    expect(screen.queryByRole("list")).toBeNull();
    expect(onGiven).toHaveBeenCalledOnce();
    expect(s.calls.given[1]).toMatchObject({
      registrarId: "r1",
      name: "ada.com",
      customerId: "c2",
      priceId: "com",
      tell: true,
    });
    expect(s.calls.given[1]?.agreed).toBeUndefined();
  });

  it("takes another price that was agreed, and keeps quiet if somebody wants that", async () => {
    const s = server([
      domain("ada.com", { prices: [price("com", 1690n), price("usd", 1990n, "USD")] }),
    ]);
    show(s);
    fireEvent.click(await screen.findByRole("button", { name: /^Give to a customer…/ }));
    const give = screen.getByRole("button", { name: "Give it to them" });
    fireEvent.click(give);
    expect(await screen.findByText("Choose whose it is.")).toBeVisible();
    await screen.findByRole("option", { name: "Annas Tulips" });
    fireEvent.change(screen.getByLabelText("Customer"), { target: { value: "c1" } });
    fireEvent.change(screen.getByLabelText("Price"), { target: { value: "usd" } });
    expect(screen.getByLabelText("Price")).toHaveDisplayValue("$19.90 a year, without tax");
    fireEvent.click(screen.getByLabelText("We agreed on another amount"));
    fireEvent.change(screen.getByLabelText("Amount a year in USD"), { target: { value: "x" } });
    fireEvent.click(give);
    expect(await screen.findByText(/^Enter an amount such as /)).toBeVisible();
    expect(s.calls.given).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Amount a year in USD"), { target: { value: "12.5" } });
    fireEvent.click(screen.getByLabelText("Write to them that they have it in their panel"));
    fireEvent.click(give);
    await waitFor(() => expect(s.calls.given).toHaveLength(1));
    expect(s.calls.given[0]).toMatchObject({ customerId: "c1", priceId: "usd", tell: false });
    expect(s.calls.given[0]?.agreed).toMatchObject({ units: 1250n, currency: "USD" });
  });

  it("says what is missing for an ending without a price", async () => {
    show(server([domain("ada.org", { prices: [] })]));
    fireEvent.click(await screen.findByRole("button", { name: /^Give to a customer…/ }));
    expect(screen.getByText(/^The ending \.org has no price here\./)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByText(/has no price here/)).toBeNull();
  });

  it("puts the host's own aside, and back", async () => {
    show(server([domain("ada.com"), domain("host.com", { trial: true })]));
    fireEvent.click(await screen.findByRole("button", { name: "It is our own: host.com" }));
    expect(await screen.findByText("Your own (1)")).toBeVisible();
    const own = screen.getByRole("list", { name: "Your own", hidden: true });
    expect(own).toHaveTextContent("at OpenSRS, for trying out");
    expect(within(own).queryByRole("button", { name: /^Give/, hidden: true })).toBeNull();
    fireEvent.click(
      within(own).getByRole("button", { name: "Somebody can have it: host.com", hidden: true }),
    );
    await waitFor(() => expect(screen.queryByText("Your own (1)")).toBeNull());
  });

  it("finds one of many, and has no buttons for readers", async () => {
    const many = Array.from({ length: 25 }, (_, i) => domain(`name-${i}.com`));
    const { unmount } = show(server(many));
    const list = await screen.findByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(20);
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "NAME-24" } });
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "zebra" } });
    expect(screen.getByText("Nothing fits.")).toBeVisible();
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Show all 25" }));
    expect(screen.getAllByRole("listitem")).toHaveLength(25);
    unmount();
    show(server(many), false);
    await screen.findByRole("list");
    expect(screen.queryByRole("button", { name: /^(Give|It is|Look)/ })).toBeNull();
  });
});
