// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AgainService,
  type ChangeOwnHolderRequest,
  DomainKey,
  DomainQuestion,
  DomainRenewal,
  HolderProof,
  HostingService,
  type LeadOwnDomainRequest,
  type OwnDomainSchema,
  OwnDomainService,
  OwnDomainState,
  ReadOwnDomainResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OwnDomainPage } from "./OwnDomainPage.tsx";
import { OwnDomains } from "./OwnDomains.tsx";
import { isMoving } from "./target.ts";

type Fields = MessageInitShape<typeof OwnDomainSchema>;

const on = (y: number, m: number, d: number) => timestampFromMs(Date.UTC(y, m - 1, d, 12));

const tulips: Fields = {
  id: "d1",
  name: "tulips.com",
  state: OwnDomainState.THERE,
  leads: { projectId: "p1", projectName: "bakery" },
  endsAt: on(2028, 1, 4),
  registeredAt: on(2027, 1, 4),
  locked: true,
  lockable: true,
  key: DomainKey.THERE,
};

const agreement =
  "As the holder of tulips.com I agree: https://www.registrar.example/terms, really.";

function server(first: Fields, more: { asks?: DomainQuestion[]; leadsHere?: boolean } = {}) {
  const calls = {
    led: [] as LeadOwnDomainRequest[],
    holders: [] as ChangeOwnHolderRequest[],
    locks: [] as boolean[],
    codes: 0,
    reminded: 0,
  };
  const now = { domain: first, refuse: undefined as ConnectError | undefined };
  const answer = (change: Fields) => {
    if (now.refuse) throw now.refuse;
    now.domain = { ...now.domain, ...change } as Fields;
    return { domain: now.domain };
  };
  const transport = createRouterTransport(({ service }) => {
    service(OwnDomainService, {
      readOwnDomain: () =>
        create(ReadOwnDomainResponseSchema, {
          domain: now.domain,
          holder: {
            firstName: "Anna",
            lastName: "Müller",
            street: "Marktstr. 5a",
            postcode: "10115",
            city: "Berlin",
            country: "DE",
            email: "anna@tulips.example",
            phone: "+49 30 1234567",
          },
          asks: more.asks ?? [],
          agreement,
          registrar: "OpenSRS (Tucows Domains Inc.)",
          leadsHere: more.leadsHere ?? true,
        } as MessageInitShape<typeof ReadOwnDomainResponseSchema>),
      leadOwnDomain: (r) => {
        calls.led.push(r);
        return answer({ to: { nameServers: r.nameServers, projectId: r.projectId } });
      },
      changeOwnHolder: (r) => {
        calls.holders.push(r);
        return answer({});
      },
      lockOwnDomain: (r) => {
        calls.locks.push(r.locked);
        return answer({ locked: r.locked, codeReadAt: undefined });
      },
      readMovingCode: () => {
        calls.codes++;
        return { ...answer({ locked: false, codeReadAt: on(2027, 2, 1) }), code: "secret-1" };
      },
      remindOwnHolder: () => {
        calls.reminded++;
        if (now.refuse) throw now.refuse;
        return {};
      },
    });
    service(HostingService, {
      listAccounts: () => ({
        accounts: [
          { id: "p1", name: "bakery", customerId: "c1" },
          { id: "p2", name: "roses", customerId: "c1" },
          { id: "p3", name: "others", customerId: "c2" },
        ],
      }),
    });
  });
  return { transport, calls, now };
}

const show = (s: ReturnType<typeof server>, canManage = true) =>
  renderWithApi(
    <StepUpProvider>
      <OwnDomainPage customerId="c1" domainId="d1" canManage={canManage} />
    </StepUpProvider>,
    s.transport,
  );

const card = async (name: string) =>
  within((await screen.findByRole("heading", { name })).closest("section") as HTMLElement);
const click = (name: string | RegExp, at: Pick<typeof screen, "getByRole"> = screen) =>
  fireEvent.click(at.getByRole("button", { name }));

describe("the list of domains", () => {
  const list = (domains: Fields[], sold = true, canManage = true) =>
    renderWithApi(
      <OwnDomains customerId="c1" title="Your domains" canManage={canManage} />,
      createRouterTransport(({ service }) => {
        service(OwnDomainService, { listOwnDomains: () => ({ domains }) });
        service(AgainService, { listGoods: () => ({ domains: sold }) });
      }),
    );

  it("shows where each leads, until when, and what is to do", async () => {
    const { container } = list([
      tulips,
      { ...tulips, id: "d2", name: "a.com", proof: HolderProof.OPEN },
      { ...tulips, id: "d3", name: "b.com", proof: HolderProof.LATE },
      { ...tulips, id: "d4", name: "c.com", nowhere: true },
      {
        ...tulips,
        id: "d5",
        name: "d.com",
        to: { nameServers: ["ns1.x.example"] },
        toBy: on(2027, 3, 1),
      },
      {
        ...tulips,
        id: "d6",
        name: "e.com",
        leads: { nameServers: ["ns1.x.example", "ns2.x.example"] },
        codeReadAt: on(2027, 3, 1),
      },
      { ...tulips, id: "d8", name: "g.com", renewal: DomainRenewal.UNPAID },
      { ...tulips, id: "d9", name: "h.com", renewal: DomainRenewal.ENDS },
      {
        id: "d7",
        name: "f.com",
        state: OwnDomainState.LEFT,
        leftAt: on(2027, 2, 3),
        leads: { nameServers: ["x"] },
      },
      { ...tulips, id: "d10", name: "i.com", state: OwnDomainState.OUT },
      { ...tulips, id: "d11", name: "j.com", state: OwnDomainState.OUT, comesBack: true },
      { ...tulips, id: "d12", name: "k.com", state: OwnDomainState.GONE },
      { ...tulips, id: "d13", name: "l.com", goesBackAt: on(2027, 4, 2) },
      {
        ...tulips,
        id: "d14",
        name: "m.com",
        state: OwnDomainState.WENT_BACK,
        leftAt: on(2027, 4, 2),
      },
    ]);
    const items = within(await screen.findByRole("list", { name: "Your domains" })).getAllByRole(
      "listitem",
    );
    expect(items.map((i) => i.textContent)).toEqual([
      "tulips.comRegisteredUntil January 4, 2028, leads to the project bakery.",
      "a.comConfirm the addressUntil January 4, 2028, leads to the project bakery.",
      "b.comDoes not workUntil January 4, 2028, leads to the project bakery.",
      "c.comLeads nowhereUntil January 4, 2028.",
      "d.comBeing changedUntil January 4, 2028, leads to the project bakery.",
      "e.comCan move awayUntil January 4, 2028, leads to ns1.x.example, ns2.x.example.",
      "g.comNot paidUntil January 4, 2028, leads to the project bakery.",
      "h.comEndsUntil January 4, 2028, leads to the project bakery.",
      "f.comMoved awaySince February 3, 2027.",
      "i.comRan outOn January 4, 2028.",
      "j.comComes backOn January 4, 2028.",
      "k.comGoneOn January 4, 2028.",
      "l.comGoes backUntil January 4, 2028, leads to the project bakery.",
      "m.comWent backSince April 2, 2027.",
    ]);
    expect(screen.getByRole("link", { name: "tulips.com" })).toHaveAttribute(
      "href",
      "/panel/domains/c1/d1",
    );
    expect(
      await screen.findByRole("link", { name: "Order a domain, or move one here…" }),
    ).toHaveAttribute("href", "/panel/order?customer=c1&what=domain");
    await expectAccessible(container);
  });

  it("says that there are none, and offers none where none are sold", async () => {
    list([], false);
    expect(await screen.findByText(/^None yet/)).toBeVisible();
    expect(screen.queryByRole("link", { name: "Order a domain, or move one here…" })).toBeNull();
  });

  it("looks again only for what takes minutes", () => {
    const d = (more: Fields) => ({ ...tulips, ...more }) as never;
    expect(isMoving(d({}))).toBe(false);
    expect(isMoving(d({ state: OwnDomainState.COMING }))).toBe(true);
    expect(isMoving(d({ to: { projectId: "p2" } }))).toBe(true);
    expect(isMoving(d({ to: { projectId: "p2" }, late: true }))).toBe(false);
    expect(isMoving(d({ to: { nameServers: ["x"] }, toBy: on(2027, 3, 1) }))).toBe(false);
    expect(isMoving(d({ state: OwnDomainState.OUT }))).toBe(false);
    expect(isMoving(d({ state: OwnDomainState.OUT, comesBack: true }))).toBe(true);
    expect(isMoving(d({ state: OwnDomainState.OUT, comesBack: true, late: true }))).toBe(false);
  });
});

describe("a domain", () => {
  it("shows all of it, and lets only read who may not change it", async () => {
    const { container } = show(server(tulips), false);
    expect(await screen.findByRole("heading", { name: "tulips.com" })).toBeVisible();
    expect(screen.getByText(/^Registered until January 4, 2028, with OpenSRS/)).toBeVisible();
    expect(screen.getByRole("link", { name: "bakery" })).toHaveAttribute(
      "href",
      "/panel/projects/p1/domains/tulips.com",
    );
    expect((await card("Whose it is")).getByText("Anna Müller")).toBeVisible();
    expect(screen.getByText("Germany")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    await expectAccessible(container);
  });

  it("says whether it is renewed, and until when to pay", async () => {
    const of = async (more: Fields, title: string | RegExp) => {
      const view = show(server({ ...tulips, ...more } as Fields));
      const at = await screen.findByText(title);
      const text = at.parentElement?.textContent ?? "";
      const links = screen.getAllByRole("link").map((l) => l.getAttribute("href"));
      view.unmount();
      return { text, links };
    };
    const fine = await of({ renewal: DomainRenewal.RENEWS }, /^It renews by itself each year/);
    expect(fine.links).toContain("/panel/products");
    const bill = { billId: "i7", payBy: on(2027, 12, 25) };
    const title = "Its next year is not paid yet: please do that by December 25, 2027";
    const trusted = await of({ renewal: DomainRenewal.TRUSTED, ...bill }, title);
    expect(trusted.links).toContain("/panel/bills/c1/i7");
    expect(trusted.text).not.toContain("runs out");
    const unpaid = await of({ renewal: DomainRenewal.UNPAID, ...bill }, title);
    expect(unpaid.text).toContain("Otherwise it runs out on January 4, 2028.");
    const out = "It is not renewed, and runs out on January 4, 2028";
    const later = timestampFromMs(Date.now() + 864e5);
    const ends = await of({ renewal: DomainRenewal.ENDS, contractEndsOn: later }, out);
    expect(ends.text).toMatch(/Its contract ends on .* let it go on under What you have/);
    const over = await of({ renewal: DomainRenewal.ENDS, contractEndsOn: on(2026, 1, 3) }, out);
    expect(over.text).toContain("Its contract has ended on January 3, 2026.");
    expect(over.text).toContain("ask us, or move it to another provider before.");
  });

  it("leads to name servers elsewhere, and back", async () => {
    const s = server(tulips);
    const { container } = show(s);
    const part = await card("Where it leads");
    click("Have it lead elsewhere…", part);
    const form = within(await screen.findByRole("form", { name: "Have it lead elsewhere" }));
    // Its DNS is in a project already, so there is nothing to choose.
    expect(form.queryByRole("radio")).toBeNull();
    expect(form.getByText(/take its records along: they are in the project bakery/)).toBeVisible();
    fireEvent.change(form.getByLabelText("Name servers"), { target: { value: "ns1.x.example" } });
    click("Have it lead there", form);
    expect(await form.findByText("Enter at least two name servers")).toBeVisible();
    expect(s.calls.led).toHaveLength(0);
    await expectAccessible(container);
    fireEvent.change(form.getByLabelText("Name servers"), {
      target: { value: "ns1.x.example, ns2.x.example\n" },
    });
    s.now.refuse = new ConnectError("ns1.x.example cannot be one", Code.InvalidArgument);
    click("Have it lead there", form);
    expect(await form.findByText("Ns1.x.example cannot be one.")).toBeVisible();
    s.now.refuse = undefined;
    s.now.domain = { ...s.now.domain, toBy: on(2027, 2, 3) } as Fields;
    click("Have it lead there", form);
    expect(await screen.findByText("It is to lead to ns1.x.example, ns2.x.example.")).toBeVisible();
    expect(s.calls.led.at(-1)).toMatchObject({
      customerId: "c1",
      id: "d1",
      projectId: "",
      nameServers: ["ns1.x.example", "ns2.x.example"],
    });
    expect(screen.getByText(/everybody has to forget that first\. It is done about/)).toBeVisible();
    expect(screen.queryByRole("form")).toBeNull();
    click("Leave it where it is");
    await waitFor(() =>
      expect(s.calls.led.at(-1)).toMatchObject({ projectId: "p1", nameServers: [] }),
    );
  });

  it("leads from elsewhere to one of their projects", async () => {
    const s = server({ ...tulips, leads: { nameServers: ["ns1.x.example", "ns2.x.example"] } });
    show(s);
    click("Have it lead elsewhere…", await card("Where it leads"));
    const form = within(await screen.findByRole("form"));
    expect(await form.findByRole("radio", { name: /^To a project here/ })).toBeChecked();
    const project = form.getByLabelText("Project");
    expect(
      within(project)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["bakery", "roses"]);
    fireEvent.change(project, { target: { value: "p2" } });
    click("Have it lead there", form);
    await waitFor(() => expect(s.calls.led[0]).toMatchObject({ projectId: "p2", nameServers: [] }));
    expect(await screen.findByText(/^This takes some minutes/)).toBeVisible();
  });

  it("offers a project again once its DNS is gone, and none without name servers", async () => {
    const lost = { ...tulips, nowhere: true };
    const one = show(server(lost));
    expect(await screen.findByText(/has no DNS for it any more/)).toBeVisible();
    click("Have it lead elsewhere…");
    expect(await screen.findByRole("option", { name: "bakery" })).toBeInTheDocument();
    one.unmount();
    show(server(lost, { leadsHere: false }));
    await screen.findByText(/has no DNS for it any more/);
    click("Have it lead elsewhere…");
    expect(await screen.findByLabelText("Name servers")).toBeVisible();
    expect(screen.queryByRole("radio")).toBeNull();
  });

  it("changes the holder, who agrees to the registrar's terms", async () => {
    const s = server(tulips, { asks: [DomainQuestion.US_PURPOSE] });
    const { container } = show(s);
    click("Change the holder…", await card("Whose it is"));
    const form = within(await screen.findByRole("form", { name: "Change the holder" }));
    expect(form.getByLabelText("First name")).toHaveValue("Anna");
    expect(form.queryByText(/may write to/)).toBeNull();
    fireEvent.change(form.getByLabelText("First name"), { target: { value: "Bert" } });
    fireEvent.change(form.getByLabelText("Email address"), { target: { value: "bert@x.example" } });
    expect(form.getByText(/may write to bert@x.example/)).toBeVisible();
    expect(form.getByRole("link", { name: "registrar.example" })).toHaveAttribute(
      "href",
      "https://www.registrar.example/terms",
    );
    fireEvent.click(form.getByRole("checkbox", { name: agreement }));
    click("Change the holder", form);
    // The question of the ending is open.
    await waitFor(() => expect(container.querySelector("[aria-invalid=true]")).toHaveFocus());
    expect(s.calls.holders).toHaveLength(0);
    await expectAccessible(container);
    const purpose = container.querySelector("select[aria-invalid=true]") as HTMLElement;
    fireEvent.change(purpose, { target: { value: "P3" } });
    fireEvent.click(form.getByRole("checkbox", { name: agreement }));
    click("Change the holder", form);
    expect(await form.findByText("It cannot be changed without this.")).toBeVisible();
    expect(s.calls.holders).toHaveLength(0);
    fireEvent.click(form.getByRole("checkbox", { name: agreement }));
    click("Change the holder", form);
    await waitFor(() => expect(screen.queryByRole("form")).toBeNull());
    expect(s.calls.holders[0]).toMatchObject({
      id: "d1",
      agreed: agreement,
      holder: {
        firstName: "Bert",
        email: "bert@x.example",
        answers: [{ question: DomainQuestion.US_PURPOSE, value: "P3" }],
      },
    });
  });

  it("has the holder reminded", async () => {
    const s = server({
      ...tulips,
      proof: HolderProof.OPEN,
      proofBy: on(2027, 1, 19),
      holderEmail: "anna@tulips.example",
    });
    show(s);
    expect(
      await screen.findByText(/wrote to anna@tulips.example.*by January 19, 2027, or the domain/),
    ).toBeVisible();
    s.now.refuse = new ConnectError("the registrar does not answer", Code.Unavailable);
    click("Have the email sent again");
    expect(await screen.findByText("The registrar does not answer.")).toBeVisible();
    s.now.refuse = undefined;
    click("Have the email sent again");
    expect(await screen.findByText("It is on its way once more.")).toBeVisible();
    expect(s.calls.reminded).toBe(2);
  });

  it("gives the code to move away, and locks it again", async () => {
    const s = server({ ...tulips, staysUntil: on(2027, 3, 5) });
    const { container } = show(s);
    const part = await card("Moving it to another provider");
    expect(part.getByText("It is locked: nobody can move it away.")).toBeVisible();
    expect(part.getByText(/Until March 5, 2027, a move can be refused/)).toBeVisible();
    click("Get the code…", part);
    expect(
      part.getByText(/^Its lock goes, and all owners get an email.*for 60 days\.$/),
    ).toBeVisible();
    expect(s.calls.codes).toBe(0);
    expect(part.getAllByRole("button").map((b) => b.textContent)).toEqual([
      "Show me the code",
      "Cancel",
    ]);
    click("Show me the code", part);
    expect(await part.findByLabelText("Code")).toHaveValue("secret-1");
    expect(part.getByText(/leave the name servers as they are/)).toBeVisible();
    expect(await part.findByText(/^It is not locked/)).toBeVisible();
    await expectAccessible(container);
    click("Lock it", part);
    expect(await part.findByText("It is locked: nobody can move it away.")).toBeVisible();
    expect(part.queryByLabelText("Code")).toBeNull();
    click("Unlock it", part);
    await waitFor(() => expect(s.calls.locks).toEqual([true, false]));
  });

  it("says when somebody got the code, and where there is no lock", async () => {
    show(
      server({
        ...tulips,
        name: "tulips.de",
        locked: false,
        lockable: false,
        codeReadAt: on(2027, 2, 1),
      }),
    );
    const part = await card("Moving it to another provider");
    expect(part.getByText(/^Its registry has no lock/)).toBeVisible();
    expect(part.getByText(/^Somebody got its code on Feb 1, 2027/)).toBeVisible();
    expect(part.queryByRole("button", { name: "Lock it" })).toBeNull();
    click("Get the code…", part);
    // That rule is not for countries.
    expect(part.getByText(/^All owners get an email\. It costs nothing/)).not.toHaveTextContent(
      "60 days",
    );
  });

  it("only lets the holder change of one that comes, and nothing of one that left", async () => {
    const coming = show(server({ ...tulips, state: OwnDomainState.COMING, late: true }));
    expect(await screen.findByText(/^This takes longer than usual/)).toBeVisible();
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Change the holder…"]);
    coming.unmount();
    show(server({ ...tulips, state: OwnDomainState.LEFT, leftAt: on(2027, 2, 3) }));
    expect(
      await screen.findByText(/^It is with another provider since February 3, 2027/),
    ).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("heading", { name: "Whose it is" })).toBeNull();
    expect(screen.getByText(/^Its DNS is still in the project/)).toBeVisible();
  });

  it("says of one that ran out how to have it back, and until when", async () => {
    const out = {
      ...tulips,
      state: OwnDomainState.OUT,
      backUntil: on(2028, 3, 14),
      renewal: DomainRenewal.ENDS,
    };
    const of = async (more: Fields, title: string, canManage = true) => {
      const view = show(server({ ...out, ...more } as Fields), canManage);
      const at = (await screen.findByText(title)).parentElement as HTMLElement;
      const got = {
        text: at.textContent ?? "",
        links: within(at)
          .queryAllByRole("link")
          .map((l) => l.getAttribute("href")),
      };
      // Nobody can change its holder now.
      expect(screen.queryByRole("heading", { name: "Whose it is" })).toBeNull();
      await expectAccessible(view.container);
      view.unmount();
      return got;
    };
    const title = "You can still have it back";
    const early = await of({ backEarly: true, backEarlyUntil: on(2028, 2, 13) }, title);
    expect(early.text).toContain("Until February 13, 2028, that costs what a year costs.");
    expect(early.text).toContain("It is possible until March 14, 2028. After that, anybody can");
    expect(early.links).toEqual(["/panel/order?customer=c1&back=d1"]);
    const unknown = await of({ backEarly: true, backUntil: undefined }, title);
    expect(unknown.text).toContain("For now, that costs what a year costs.");
    expect(unknown.text).not.toContain("It is possible until");
    const late = await of({}, title, false);
    expect(late.text).toContain("The registry wants more for that by now than for a year.");
    expect(late.links).toEqual([]);
    const bill = { billId: "i7", renewal: DomainRenewal.UNPAID };
    const unpaid = await of({ ...bill, backEarly: true, backEarlyUntil: on(2028, 2, 13) }, title);
    expect(unpaid.text).toContain(
      "Pay its bill by February 13, 2028, and it comes back by itself.",
    );
    expect(unpaid.links).toEqual(["/panel/bills/c1/i7"]);
    // Ordered back once it cost more: then there is time until nobody can have it.
    const ordered = await of(bill, title);
    expect(ordered.text).toContain(
      "Pay its bill, and it comes back by itself. It is possible until",
    );
    const paid = await of({ ...bill, comesBack: true }, "We are getting it back");
    expect(paid.links).toEqual([]);
    const waits = await of({ comesBack: true, late: true }, "We are looking into it");
    expect(waits.text).toContain("Its next year is paid");
    show(server({ ...out, state: OwnDomainState.GONE } as Fields));
    expect(
      await screen.findByText(/^It ran out on January 4, 2028, and nobody had it/),
    ).toBeVisible();
  });

  it("says of one from which they withdrew when it goes back, and offers the code", async () => {
    const back = { ...tulips, goesBackAt: on(2027, 4, 2), renewal: DomainRenewal.ENDS };
    const view = show(server(back));
    const notice = await screen.findByText(/^It goes back to its registry on Apr 2, 2027/);
    expect(notice.parentElement).toHaveTextContent("get the code below before that");
    expect(screen.queryByText(/^It is not renewed/)).toBeNull();
    expect(screen.getByRole("button", { name: /code/ })).toBeVisible();
    await expectAccessible(view.container);
    view.unmount();
    show(server({ ...tulips, state: OwnDomainState.WENT_BACK, leftAt: on(2027, 4, 2) }));
    expect(
      await screen.findByText(
        "Its contract is over, and it went back to its registry on April 2, 2027. Anybody can register it now.",
      ),
    ).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
