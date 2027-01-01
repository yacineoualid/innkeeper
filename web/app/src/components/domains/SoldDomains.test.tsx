// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  DomainKey,
  DomainNotice,
  DomainRenewal,
  MoveNeeds,
  RegistrarKind,
  SoldDomainSchema,
  SoldDomainService,
  SoldDomainState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SoldDomains } from "./SoldDomains.tsx";

type Fields = Omit<MessageInitShape<typeof SoldDomainSchema>, "$typeName" | "$unknown">;

const domain = (name: string, more: Fields = {}): Fields => ({
  id: name,
  name,
  state: SoldDomainState.ACTIVE,
  customerId: "c1",
  customerName: "Annas Bakery",
  projectId: "p1",
  projectName: "annas",
  registrar: RegistrarKind.OPENPROVIDER,
  orderedAt: timestampFromMs(Date.UTC(2027, 0, 4, 10)),
  endsAt: timestampFromMs(Date.UTC(2028, 0, 4, 10)),
  key: DomainKey.THERE,
  ...more,
});

function server(domains: Fields[], refuse?: ConnectError) {
  let all = domains;
  let renewUnpaid = true;
  const calls = {
    retried: [] as string[],
    given: [] as string[],
    renewed: [] as string[],
    seen: [] as string[],
  };
  const transport = createRouterTransport(({ service }) => {
    service(SoldDomainService, {
      listSoldDomains: () => ({
        domains: all.map((d) => create(SoldDomainSchema, d)),
        renewUnpaid,
      }),
      saveDomainRenewal: (req) => {
        if (refuse) throw refuse;
        renewUnpaid = req.renewUnpaid;
        return {};
      },
      renewSoldDomain: (req) => {
        if (refuse) throw refuse;
        calls.renewed.push(req.id);
        all = all.map((d) => (d.id === req.id ? { ...d, renewal: DomainRenewal.RENEWS } : d));
        return {};
      },
      seenSoldDomain: (req) => {
        calls.seen.push(req.id);
        all = all.map((d) => (d.id === req.id ? { ...d, notice: DomainNotice.UNSPECIFIED } : d));
        return {};
      },
      retrySoldDomain: (req) => {
        calls.retried.push(req.id);
        all = all.map((d) => (d.id === req.id ? { ...d, stuck: false, problem: "" } : d));
        return {};
      },
      giveUpSoldDomain: (req) => {
        if (refuse) throw refuse;
        calls.given.push(req.id);
        all = all.map((d) =>
          d.id === req.id ? { ...d, state: SoldDomainState.LOST, stuck: false } : d,
        );
        return {};
      },
    });
  });
  return { calls, transport };
}

describe("the domains of customers", () => {
  it("says what waits for the staff, and what they can do", async () => {
    const s = server([
      domain("tulips.de", {
        state: SoldDomainState.ORDERED,
        stuck: true,
        problem: "there is not enough money in your account at Openprovider. Put some in",
      }),
      domain("roses.com", { state: SoldDomainState.ASKED, problem: "it goes on at the registry" }),
      domain("annas.example", {
        trial: true,
        projectId: "",
        projectName: "",
        nameServers: ["ns1.x.example", "ns2.x.example"],
        key: DomainKey.REFUSED,
        proofBy: timestampFromMs(Date.UTC(2027, 0, 19, 10)),
        holderEmail: "anna@example.com",
      }),
    ]);
    const { container } = renderWithApi(<SoldDomains canManage />, s.transport);
    const way = await screen.findByRole("list", { name: "On their way" });
    const [first, second] = within(way).getAllByRole("listitem");
    expect(first).toHaveTextContent(/tulips\.de\s*Needs you/);
    expect(first).toHaveTextContent("There is not enough money in your account at Openprovider.");
    expect(second).toHaveTextContent(/roses\.com\s*Being registered/);
    const there = screen.getByRole("list", { name: "Registered" });
    expect(there).toHaveTextContent(
      "Until January 4, 2028, at Openprovider, for trying out, DNS at ns1.x.example, ns2.x.example",
    );
    expect(there).toHaveTextContent("has to confirm anna@example.com by January 19, 2027");
    expect(there).toHaveTextContent("so its DNS is not signed");
    expect(within(there).queryByRole("button")).toBeNull();
    // Ten or fewer need no search.
    expect(screen.queryByLabelText("Find one")).toBeNull();
    await expectAccessible(container);

    fireEvent.click(screen.getByRole("button", { name: "Go on now: tulips.de" }));
    await waitFor(() => expect(screen.queryByText("Needs you")).toBeNull());
    expect(s.calls.retried).toEqual(["tulips.de"]);

    fireEvent.click(screen.getByRole("button", { name: "Give up…: tulips.de" }));
    expect(screen.getByText(/the money for it goes back to Annas Bakery/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Give up…: tulips.de" }));
    fireEvent.click(screen.getByRole("button", { name: "Give up tulips.de" }));
    expect(await screen.findByText("Over (1)")).toBeVisible();
    expect(s.calls.given).toEqual(["tulips.de"]);
    expect(within(way).getAllByRole("listitem")).toHaveLength(1);
  });

  it("says what those need that move here", async () => {
    const until = timestampFromMs(Date.UTC(2027, 1, 3, 12));
    const moves = (name: string, needs: MoveNeeds, more: object = {}) =>
      domain(name, { state: SoldDomainState.ORDERED, move: { needs, until, ...more } });
    renderWithApi(
      <SoldDomains canManage />,
      server([
        moves("code.de", MoveNeeds.CODE),
        moves("holder.com", MoveNeeds.UNSPECIFIED, { waitsForHolder: true }),
        domain("money.com", {
          state: SoldDomainState.ORDERED,
          stuck: true,
          problem: "there is not enough money",
          move: { until },
        }),
      ]).transport,
    );
    const way = await screen.findByRole("list", { name: "On their way" });
    const [code, holder, money] = within(way).getAllByRole("listitem");
    expect(code).toHaveTextContent(/code\.de\s*Waits for the customer/);
    expect(code).toHaveTextContent(
      "they have to enter another one. If it is not here by February 3, 2027",
    );
    expect(holder).toHaveTextContent(/holder\.com\s*Moves here/);
    expect(holder).toHaveTextContent("Its holder has to agree by email.");
    // What the staff have to do comes first.
    expect(money).toHaveTextContent(/money\.com\s*Needs you/);
    expect(money).not.toHaveTextContent("the money goes back");
  });

  it("does not give up one that is there, and leaves readers without buttons", async () => {
    const waits = domain("tulips.de", { state: SoldDomainState.ASKED });
    const s = server(
      [waits],
      new ConnectError("this domain is registered already", Code.FailedPrecondition),
    );
    const view = renderWithApi(<SoldDomains canManage />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Give up…: tulips.de" }));
    fireEvent.click(screen.getByRole("button", { name: "Give up tulips.de" }));
    expect(await screen.findByText("This domain is registered already.")).toBeVisible();
    view.unmount();
    renderWithApi(<SoldDomains canManage={false} />, server([waits]).transport);
    expect(await screen.findByText("tulips.de")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("says what is not renewed, and has it renewed all the same", async () => {
    const soon = timestampFromMs(Date.now() + 9 * 24 * 60 * 60 * 1000);
    const bill = { billId: "i7", billNumber: "INV-7", endsAt: soon };
    const s = server([
      domain("trusted.com", { renewal: DomainRenewal.TRUSTED, ...bill }),
      domain("unpaid.com", { renewal: DomainRenewal.UNPAID, ...bill }),
      domain("unbilled.com", { renewal: DomainRenewal.UNPAID, endsAt: soon }),
      domain("far.com", {
        renewal: DomainRenewal.UNPAID,
        ...bill,
        endsAt: timestampFromMs(Date.now() + 90 * 24 * 60 * 60 * 1000),
      }),
      domain("over.com", { renewal: DomainRenewal.ENDS, endsAt: soon }),
      domain("fine.com", { renewal: DomainRenewal.RENEWS, endsAt: soon }),
    ]);
    const { container } = renderWithApi(<SoldDomains canManage />, s.transport);
    const item = async (name: string) =>
      within((await screen.findByText(name)).closest("li") as HTMLElement);
    const trusted = await item("trusted.com");
    expect(
      trusted.getByText(/It is renewed all the same, two days before it ends\./),
    ).toBeVisible();
    expect(trusted.getByRole("link", { name: "INV-7" })).toHaveAttribute(
      "href",
      "/console/bills/c1/i7",
    );
    expect((await item("unbilled.com")).getByText(/Nobody has billed its next year/)).toBeVisible();
    expect((await item("over.com")).getByText(/^Its contract ends/)).toBeVisible();
    expect(
      screen.getAllByRole("button", { name: /^Renew it now…/ }).map((b) => b.ariaLabel),
    ).toEqual([
      "Renew it now…: trusted.com",
      "Renew it now…: unpaid.com",
      "Renew it now…: unbilled.com",
    ]);
    const unpaid = await item("unpaid.com");
    expect(unpaid.getByText(/unless they pay, or you have it renewed/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(unpaid.getByRole("button", { name: /^Renew it now…/ }));
    expect(
      unpaid.getByText(/You pay Openprovider for that, and nobody can take it back/),
    ).toBeVisible();
    expect(s.calls.renewed).toHaveLength(0);
    fireEvent.click(unpaid.getByRole("button", { name: "Renew unpaid.com" }));
    await waitFor(() => expect(unpaid.queryByRole("button")).toBeNull());
    expect(s.calls.renewed).toEqual(["unpaid.com"]);
  });

  it("says how those that ran out come back, and ends their contract", async () => {
    const out = {
      state: SoldDomainState.OUT,
      backUntil: timestampFromMs(Date.UTC(2028, 2, 14, 10)),
    };
    const s = server([
      domain("over.com", { ...out, renewal: DomainRenewal.ENDS }),
      domain("unpaid.com", {
        ...out,
        renewal: DomainRenewal.UNPAID,
        billId: "i7",
        billNumber: "INV-7",
        backEarly: true,
        backEarlyUntil: timestampFromMs(Date.UTC(2028, 1, 13, 10)),
      }),
      domain("paid.com", {
        ...out,
        renewal: DomainRenewal.RENEWS,
        stuck: true,
        problem: "it ran out although it is paid",
      }),
      domain("back.com", {
        renewal: DomainRenewal.ENDS,
        goesBackAt: timestampFromMs(Date.UTC(2027, 3, 2, 10)),
      }),
      domain("fine.com", { renewal: DomainRenewal.RENEWS }),
    ]);
    const { container } = renderWithApi(<SoldDomains canManage />, s.transport);
    const list = await screen.findByRole("list", { name: "Ran out" });
    const [over, unpaid] = within(list).getAllByRole("listitem");
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(over).toHaveTextContent(/over\.com\s*Ran out/);
    expect(over).toHaveTextContent("Ran out on January 4, 2028, at Openprovider");
    expect(over).toHaveTextContent(
      "Its contract has ended, and its owners can order it back. That costs you more than a year now. It is possible until March 14, 2028.",
    );
    expect(within(over as HTMLElement).queryByRole("button")).toBeNull();
    expect(unpaid).toHaveTextContent(
      "INV-7 is not paid. Once it is, Innkeeper gets the domain back. That costs you a year now, until February 13, 2028.",
    );
    const there = within(screen.getByRole("list", { name: "Registered" })).getAllByRole("listitem");
    expect(there).toHaveLength(2);
    expect(there[0]).toHaveTextContent(/It goes back to its registry on Apr 2, 2027/);
    expect(there[1]).toHaveTextContent(/^fine\.com/);
    const paid = within(screen.getByRole("list", { name: "On their way" }));
    expect(
      paid.getByText(/^Its next year is paid\. That costs you more than a year now/),
    ).toBeVisible();
    expect(paid.getAllByRole("button").map((b) => b.ariaLabel)).toEqual([
      "Have it back now…: paid.com",
      "End its contract…: paid.com",
    ]);
    await expectAccessible(container);

    fireEvent.click(paid.getByRole("button", { name: /^Have it back now/ }));
    expect(paid.getByText(/^Innkeeper gets paid\.com back at once\./)).toHaveTextContent(
      "You pay Openprovider for that, and more than for a year, and nobody can take it back.",
    );
    fireEvent.click(paid.getByRole("button", { name: "Cancel" }));
    fireEvent.click(paid.getByRole("button", { name: /^End its contract/ }));
    expect(paid.getByText(/^Innkeeper does not get paid\.com back\./)).toBeVisible();
    fireEvent.click(paid.getByRole("button", { name: "Cancel" }));
    fireEvent.click(paid.getByRole("button", { name: /^End its contract/ }));
    expect(s.calls.given).toEqual([]);
    fireEvent.click(paid.getByRole("button", { name: "End the contract of paid.com" }));
    await waitFor(() => expect(s.calls.given).toEqual(["paid.com"]));

    const other = within(unpaid as HTMLElement);
    fireEvent.click(other.getByRole("button", { name: /^Have it back now/ }));
    expect(other.getByText(/^Innkeeper gets unpaid\.com back/)).not.toHaveTextContent("more than");
    fireEvent.click(other.getByRole("button", { name: "Have unpaid.com back" }));
    await waitFor(() => expect(s.calls.renewed).toEqual(["unpaid.com"]));
  });

  it("shows what was noticed at the registrar until somebody has seen it", async () => {
    const s = server([
      domain("a.com", { notice: DomainNotice.RENEWED }),
      domain("b.com", { notice: DomainNotice.RENEWS_ITSELF }),
      domain("c.com", { stuck: true, problem: "there is not enough money" }),
    ]);
    renderWithApi(<SoldDomains canManage />, s.transport);
    expect(await screen.findByText(/Somebody renewed it at your registrar/)).toBeVisible();
    expect(screen.getByText(/Turn that off there/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: /^I have seen it/ }));
    await waitFor(() => expect(screen.queryByText(/Somebody renewed it/)).toBeNull());
    expect(s.calls.seen).toEqual(["a.com"]);
    // One that is registered can go on, and is not given up.
    expect(screen.queryByRole("button", { name: /^Give up/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Go on now: c.com" }));
    await waitFor(() => expect(s.calls.retried).toEqual(["c.com"]));
  });

  it("asks what happens to those that nobody paid", async () => {
    const one = renderWithApi(<SoldDomains canManage />, server([domain("a.com")]).transport);
    const box = await screen.findByRole("switch", { name: /^Renew a domain also if/ });
    expect(box).toBeChecked();
    fireEvent.click(box);
    await waitFor(() => expect(box).not.toBeChecked());
    expect(screen.getByText("It is not renewed, and runs out")).toBeVisible();
    one.unmount();
    const two = renderWithApi(
      <SoldDomains canManage />,
      server([domain("a.com")], new ConnectError("nothing is sold here", Code.NotFound)).transport,
    );
    fireEvent.click(await screen.findByRole("switch"));
    expect(await screen.findByText("Nothing is sold here.")).toBeVisible();
    expect(screen.getByRole("switch")).toBeChecked();
    two.unmount();
    renderWithApi(<SoldDomains canManage={false} />, server([domain("a.com")]).transport);
    expect(await screen.findByRole("switch")).toBeDisabled();
  });

  it("finds one among many, and shows some at first", async () => {
    const many = Array.from({ length: 60 }, (_, i) =>
      domain(`d${String(i).padStart(2, "0")}.example`),
    );
    many.push(domain("zebra.example", { customerName: "Zoo" }));
    renderWithApi(<SoldDomains canManage />, server(many).transport);
    const items = async () =>
      within(await screen.findByRole("list", { name: "Registered" })).getAllByRole("listitem");
    expect(await items()).toHaveLength(50);
    fireEvent.change(screen.getByLabelText("Find one"), { target: { value: " zoo" } });
    expect(await items()).toHaveLength(1);
    fireEvent.change(screen.getByLabelText("Find one"), { target: { value: "nothing" } });
    expect(screen.getByText("Nothing fits.")).toBeVisible();
    fireEvent.change(screen.getByLabelText("Find one"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Show all 61" }));
    expect(await items()).toHaveLength(61);
  });

  it("is not there without any", async () => {
    renderWithApi(
      <>
        <SoldDomains canManage />
        <p>below</p>
      </>,
      server([]).transport,
    );
    expect(await screen.findByText("below")).toBeVisible();
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText("Domains of your customers")).toBeNull();
  });
});
