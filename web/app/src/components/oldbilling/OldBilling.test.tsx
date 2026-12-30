// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListOldClientsResponseSchema,
  OldBillingService,
  OldChoiceKind,
  OldOddKind,
  OldProductKind,
  OldQuestion,
  OldReason,
  OldThingKind,
  OldWord,
  ReadOldBillingResponseSchema,
  ReadOldClientResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import * as files from "../../lib/saveFile.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { OldBillingPage } from "./OldBillingPage.tsx";

type Reading = MessageInitShape<typeof ReadOldBillingResponseSchema>;
type Book = NonNullable<Reading["book"]>;

const on = (day: string) => timestampFromDate(new Date(`${day}T00:00:00Z`));

const book = {
  readAt: on("2026-12-29"),
  readBy: "Ada",
  keptUntil: on("2027-03-29"),
  version: "9.0.11",
  day: on("2026-12-28"),
  trust: {
    known: true,
    roundedPerLine: true,
    bills: { good: 200, all: 200 },
    paid: { good: 98, all: 100 },
    again: { good: 120, all: 120 },
  },
  totals: [
    {
      currency: "EUR",
      clients: 3,
      bills: 1,
      owed: "11.90",
      held: "0.00",
      credit: "5.00",
      yearThere: "1000.00",
      yearHere: "1010.00",
      agree: 2,
      differences: [{ reason: OldReason.TAX, amount: "10.00", clients: 1 }],
    },
  ],
  clients: 5,
  coming: 3,
  withNothing: 2,
  unbilled: 1,
  products: [
    {
      key: "1",
      name: "Small",
      kind: OldProductKind.PRODUCT,
      package: "starter",
      count: 2,
      word: OldWord.COMES,
      text: "It becomes a new product with the plan Starter.",
      hosting: true,
      answer: { answer: { case: "planId", value: "p1" } },
    },
    {
      key: "3",
      name: "Many",
      kind: OldProductKind.PRODUCT,
      count: 1,
      word: OldWord.DECIDE,
      text: "It is for resellers. Which plan do they get here?",
      hosting: true,
      forResellers: true,
    },
  ],
  here: [
    { id: "p1", name: "Starter", kind: OldChoiceKind.PLAN },
    { id: "p2", name: "Large", kind: OldChoiceKind.PLAN },
    { id: "r1", name: "Resellers", kind: OldChoiceKind.RESELLER_PLAN },
  ],
  open: { products: 1, services: 1 },
} satisfies Book;

const john = {
  number: 12n,
  name: "John Smith",
  email: "john@shoes.example",
  status: "Active",
  currency: "EUR",
  word: OldWord.COMES,
  text: "They become a new customer.",
  owed: "11.90",
  credit: "0.00",
  yearThere: "142.80",
  yearHere: "152.80",
  differences: [{ reason: OldReason.TAX, amount: "10.00", clients: 1 }],
  open: 1,
};

/** A control plane that writes down what it is asked for. */
function show(read: Reading | (() => Reading), { canManage = true, fails = false } = {}) {
  const calls: string[] = [];
  const say = (what: string) => {
    calls.push(what);
    return {};
  };
  const text = (m: unknown) =>
    JSON.stringify(m, (k, v) =>
      k.startsWith("$") || v === "" || v === false
        ? undefined
        : typeof v === "bigint"
          ? String(v)
          : v,
    );
  const view = renderWithApi(
    <StepUpProvider>
      <OldBillingPage canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, { role: "owner" });
      service(OldBillingService, {
        readOldBilling: () =>
          create(ReadOldBillingResponseSchema, {
            mostBytes: 4n << 30n,
            tables: ["tblclients", "tblinvoices"],
            from: ["203.0.113.5"],
            ...(typeof read === "function" ? read() : read),
          }),
        beginOldBillingUpload: (r) => {
          say(`begin ${r.name} ${r.size}`);
          return { have: 0n };
        },
        uploadOldBillingPart: (r) => {
          say(`part ${r.offset} ${r.data.length}`);
          return { have: r.offset + BigInt(r.data.length) };
        },
        listOldClients: (r) => {
          say(`list ${r.shown} ${r.reason} ${r.search} ${r.after}`);
          return create(ListOldClientsResponseSchema, {
            clients: r.search === "nobody" ? [] : [john],
            all: r.search === "nobody" ? 0 : 60,
            next: r.after === 0n ? 12n : 0n,
          });
        },
        readOldClient: () =>
          create(ReadOldClientResponseSchema, {
            client: john,
            users: 2,
            tickets: 3,
            customers: [{ id: "c1", name: "Johns Shoes" }],
            things: [
              {
                kind: OldThingKind.SERVICE,
                number: 7n,
                name: "Small",
                domain: "shoes.example",
                status: "Suspended",
                word: OldWord.DECIDE,
                text: "Its account is not here yet.",
                price: "10.00",
                cycle: "Monthly",
                next: on("2027-01-05"),
                question: OldQuestion.PROJECT,
                projects: [{ id: "a1", name: "shoes" }],
              },
              {
                kind: OldThingKind.ADDON,
                number: 3n,
                of: 7n,
                name: "Backup",
                status: "Active",
                word: OldWord.DECIDE,
                text: "WHMCS does not bill it.",
                question: OldQuestion.FROM,
              },
              {
                kind: OldThingKind.DOMAIN,
                number: 4n,
                name: "shoes.example",
                domain: "shoes.example",
                status: "Active",
                word: OldWord.BEHIND,
                text: "It stays where it is.",
                answer: { behind: true },
              },
            ],
          }),
        listOldOdds: (r) => {
          say(`odds ${r.kind}`);
          return {
            odds: [
              {
                client: 12n,
                clientName: "John Smith",
                invoice: 90n,
                text: "the bill is paid",
                is: "1.00",
                should: "0.00",
              },
            ],
            all: 2,
          };
        },
        decideOldProduct: (r) => {
          if (fails) throw new ConnectError("choose something else", Code.InvalidArgument);
          return say(`product ${r.key} ${text(r.answer?.answer)}`);
        },
        decideOldClient: (r) => say(`client ${r.number} ${text(r.answer)}`),
        decideOldThing: (r) => say(`thing ${r.kind} ${r.number} ${text(r.answer)}`),
        setOldClientsWanted: (r) => say(`everybody ${r.everybody}`),
        saveOldClients: () => {
          say("save");
          return { fileName: "clients.csv", csv: new Uint8Array([65]) };
        },
        saveOldBillingReport: () => {
          say("report");
          return { fileName: "whmcs.md", text: "- Clients: 5" };
        },
        forgetOldBilling: () => say("forget"),
        askOldBilling: (r) => {
          if (r.url.includes("inside"))
            throw new ConnectError("write the address", Code.InvalidArgument);
          return say(`ask ${r.url} ${r.identifier} ${r.secret} ${r.inside}`);
        },
        stopAskingOldBilling: () => say("stop"),
      });
    }),
  );
  return { calls, ...view };
}

const section = (name: string) =>
  within(screen.getByRole("heading", { name }).closest("section") as HTMLElement);

describe("the page for whoever leaves WHMCS", () => {
  it("says how to get the database, and uploads it in parts", async () => {
    let read = false;
    const { calls, container } = show(() => (read ? { reading: true } : {}));
    expect(await screen.findByRole("textbox", { name: "Command" })).toHaveValue(
      "mysqldump --single-transaction --no-tablespaces whmcs tblclients tblinvoices | gzip > whmcs.sql.gz",
    );
    expect(screen.queryByRole("heading", { name: "The money" })).not.toBeInTheDocument();
    await expectAccessible(container);
    const input = screen.getByLabelText("Dump of the database");
    fireEvent.change(input, { target: { files: [new File([], "whmcs.sql")] } });
    expect(await screen.findByText("This file is empty.")).toBeInTheDocument();
    read = true;
    const file = new File([new Uint8Array((1 << 20) + 5)], "whmcs.sql.gz");
    fireEvent.change(input, { target: { files: [file] } });
    expect(await screen.findByText(/Innkeeper reads the dump, and deletes it/)).toBeInTheDocument();
    expect(calls).toEqual(["begin whmcs.sql.gz 1048581", "part 0 1048576", "part 1048576 5"]);
    expect(screen.queryByRole("button", { name: /Choose the dump/ })).not.toBeInTheDocument();
  });

  it("goes on with a file that is not whole, and says what was wrong with the last one", async () => {
    show({
      problem: "Not a dump of a database.",
      upload: { name: "whmcs.sql", size: 2048n, have: 1024n },
    });
    expect(await screen.findByText("Not a dump of a database.")).toBeInTheDocument();
    expect(screen.getByText(/whmcs.sql is not here whole/)).toHaveTextContent(
      "Choose the same file",
    );
  });

  it("says how far it can be believed, and shows what does not agree", async () => {
    const { calls, container } = show({ book });
    expect(
      await screen.findByText(/its taxes are added to the prices, and rounded for each line/),
    ).toBeInTheDocument();
    const tests = within(screen.getByRole("list", { name: "Tests" }));
    expect(tests.getAllByRole("listitem").map((i) => i.textContent?.slice(0, 14))).toEqual([
      "200 of 200 bil",
      "98 of 100 paid",
      "120 of 120 bil",
      "1 thing that a",
    ]);
    expect(tests.getAllByRole("button")).toHaveLength(2);
    fireEvent.click(tests.getByRole("button", { name: /Show them: paid bills/ }));
    expect(await screen.findByText(/John Smith \(client 12, bill 90\)/)).toBeInTheDocument();
    expect(screen.getByText("the bill is paid: 1.00, and we expect 0.00")).toBeInTheDocument();
    expect(screen.getByText(/These are 1 of 2/)).toBeInTheDocument();
    expect(calls).toContain(`odds ${OldOddKind.PAID}`);
    await expectAccessible(container);
  });

  it("shows no sum of what comes if it does not understand WHMCS", async () => {
    show({
      book: {
        ...book,
        trust: {
          known: false,
          missing: ["the table tbltax"],
          sumsNeedThem: true,
          unknown: [{ word: "cycle: Fortnightly", times: 2 }],
          against: ["whether taxes are in the prices"],
        },
        totals: [
          { currency: "EUR", clients: 3, bills: 2, owed: "11.90", credit: "5.00", held: "3.00" },
        ],
      },
    });
    expect(
      await screen.findByText("Innkeeper does not understand how your WHMCS reckons"),
    ).toBeInTheDocument();
    expect(screen.getByText("the table tbltax.")).toBeInTheDocument();
    expect(screen.getByText("cycle: Fortnightly (2 times)")).toBeInTheDocument();
    expect(screen.getByText(/A setting of WHMCS says something else/)).toBeInTheDocument();
    const money = within(screen.getByRole("region", { name: "In EUR" }));
    expect(money.getByText("Owed now, of 2 bills")).toBeInTheDocument();
    expect(money.getByText("On its way, or collected by others")).toBeInTheDocument();
    expect(money.queryByText(/A year with/)).not.toBeInTheDocument();
  });

  it("has both sums, and leads to those for whom they differ", async () => {
    const { calls } = show({ book });
    const money = within(await screen.findByRole("region", { name: "In EUR" }));
    expect(money.getByText("€1,000.00")).toBeInTheDocument();
    expect(money.getByText("€1,010.00")).toBeInTheDocument();
    expect(money.getByText(/The same|They are the same for 2 clients/)).toHaveTextContent(
      "+€10.00 in all",
    );
    fireEvent.click(money.getByRole("button", { name: "1 client: Another tax, EUR" }));
    await waitFor(() => expect(calls).toContain(`list 2 ${OldReason.TAX}  0`));
    expect(
      screen.getByText(/Only those with another sum because of this: Another tax/),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show all with another sum" }));
    await waitFor(() => expect(calls).toContain("list 2 0  0"));
    fireEvent.click(screen.getByRole("button", { name: "Show whose they are" }));
    await waitFor(() => expect(calls).toContain("list 1 0  0"));
  });

  it("decides what a product becomes", async () => {
    const { calls } = show({ book });
    const small = await screen.findByRole("combobox", { name: "What Small becomes" });
    expect(small).toHaveValue("planId:p1");
    expect(within(small).queryByRole("option", { name: "Resellers" })).not.toBeInTheDocument();
    const many = screen.getByRole("combobox", { name: "What Many becomes" });
    expect(many).toHaveValue("");
    fireEvent.change(many, { target: { value: "resellerPlanId:r1" } });
    await waitFor(() =>
      expect(calls).toContain('product 3 {"case":"resellerPlanId","value":"r1"}'),
    );
    fireEvent.change(small, { target: { value: "behind" } });
    await waitFor(() => expect(calls).toContain('product 1 {"case":"behind","value":true}'));
    expect(screen.queryByRole("button", { name: /As proposed/ })).not.toBeInTheDocument();
  });

  it("folds a long list of addons, and never one that has to be decided", async () => {
    const addon = (n: number) => ({
      ...book.products[0],
      key: `addon:${n}`,
      name: `Backup ${n}`,
      kind: OldProductKind.ADDON,
      word: n === 1 ? OldWord.DECIDE : OldWord.COMES,
    });
    show({ book: { ...book, products: [...book.products, ...[1, 2, 3, 4, 5, 6, 7].map(addon)] } });
    const first = within(await screen.findByRole("list", { name: "What you sell there" }));
    expect(first.getAllByRole("listitem")).toHaveLength(3);
    expect(first.getByText("Backup 1")).toBeInTheDocument();
    expect(screen.getByText("6 addons and lines entered by hand")).toBeInTheDocument();
  });

  it("takes a decision back", async () => {
    const products = [{ ...book.products[0], decided: true }];
    const { calls } = show({ book: { ...book, products } });
    fireEvent.click(await screen.findByRole("button", { name: "As proposed: Small" }));
    await waitFor(() => expect(calls).toContain("product 1 undefined"));
  });

  it("says what is wrong with a decision", async () => {
    show({ book }, { fails: true });
    fireEvent.change(await screen.findByRole("combobox", { name: "What Small becomes" }), {
      target: { value: "other" },
    });
    expect(await screen.findByText(/choose something else/i)).toBeInTheDocument();
  });

  it("finds clients, and goes through their pages", async () => {
    const { calls } = show({ book });
    expect(
      await screen.findByText(/Owes €11.90, is billed €142.80 in a year, and €152.80 here/),
    ).toHaveTextContent("Another tax: +€10.00");
    fireEvent.click(screen.getByRole("button", { name: "The next ones" }));
    await waitFor(() => expect(calls).toContain("list 0 0  12"));
    fireEvent.click(await screen.findByRole("button", { name: "The ones before" }));
    fireEvent.click(screen.getByRole("radio", { name: "Staying behind" }));
    await waitFor(() => expect(calls).toContain("list 3 0  0"));
    fireEvent.change(screen.getByRole("searchbox", { name: "Find" }), {
      target: { value: "nobody" },
    });
    expect(await screen.findByText("Nobody is found by that.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch", { name: "Bring those who have nothing, too" }));
    await waitFor(() => expect(calls).toContain("everybody true"));
  });

  it("decides for one client", async () => {
    const { calls, container } = show({ book });
    fireEvent.click(await screen.findByRole("button", { name: "Decide 1: John Smith" }));
    const one = within(await screen.findByRole("region", { name: "John Smith" }));
    await expectAccessible(container);
    expect(one.getByText(/Besides: 2 people can sign in there, 3 tickets/)).toBeInTheDocument();
    expect(
      one.getByText(/Service 7 · Suspended there · €10.00, Monthly · next on/),
    ).toBeInTheDocument();
    const who = one.getByRole("combobox", { name: "Who John Smith becomes" });
    expect(who).toHaveValue("new");
    fireEvent.change(who, { target: { value: "c1" } });
    await waitFor(() => expect(calls).toContain('client 12 {"case":"customerId","value":"c1"}'));
    fireEvent.change(who, { target: { value: "proposed" } });
    await waitFor(() => expect(calls).toContain("client 12 {}"));

    expect(one.getByRole("button", { name: "It is this one" })).toBeDisabled();
    fireEvent.change(one.getByRole("combobox", { name: "Project of Small, shoes.example" }), {
      target: { value: "a1" },
    });
    fireEvent.click(one.getByRole("button", { name: "It is this one" }));
    await waitFor(() => expect(calls).toContain('thing 1 7 {"projectId":"a1"}'));
    fireEvent.click(one.getByRole("button", { name: "It has no project: Small, shoes.example" }));
    await waitFor(() => expect(calls).toContain('thing 1 7 {"noProject":true}'));

    fireEvent.change(one.getByLabelText("Billed from, Backup"), {
      target: { value: "2027-02-01" },
    });
    fireEvent.click(one.getByRole("button", { name: "Bill it from then on" }));
    await waitFor(() =>
      expect(calls.some((c) => c.startsWith('thing 2 3 {"from":{"seconds":"1801440000"'))).toBe(
        true,
      ),
    );
    fireEvent.click(one.getByRole("button", { name: "It costs nothing: Backup" }));
    await waitFor(() => expect(calls).toContain('thing 2 3 {"unbilled":true}'));

    fireEvent.click(one.getByRole("button", { name: "Take my answer back: shoes.example" }));
    await waitFor(() => expect(calls).toContain("thing 3 4 undefined"));
    fireEvent.click(one.getByRole("button", { name: "Leave it behind: Backup" }));
    await waitFor(() => expect(calls).toContain('thing 2 3 {"behind":true}'));
  });

  it("saves the list, and deletes all of it", async () => {
    const saved = vi.fn(() => "blob:x");
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: saved, revokeObjectURL: vi.fn() }));
    const { calls } = show({ book });
    fireEvent.click(await screen.findByRole("button", { name: "Save the list of clients" }));
    await waitFor(() => expect(saved).toHaveBeenCalled());
    fireEvent.click(screen.getByRole("button", { name: "Delete all of it…" }));
    fireEvent.click(await screen.findByRole("button", { name: "Delete it" }));
    await waitFor(() => expect(calls).toContain("forget"));
    vi.unstubAllGlobals();
  });

  it("lets others only look", async () => {
    show({ book }, { canManage: false });
    expect(await screen.findByRole("list", { name: "What you sell there" })).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Decide 1: John Smith" }));
    await screen.findByRole("region", { name: "John Smith" });
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
    for (const name of [
      /Read a newer/,
      /Save the list/,
      /Delete all/,
      /behind/,
      /no project/,
      /report/,
    ])
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });

  it("asks WHMCS itself, with a key", async () => {
    let words: Book["words"] | undefined;
    const { calls, container } = show(() => ({ book: { ...book, words } }));
    fireEvent.click(await screen.findByText("Ask it…"));
    const form = within(await screen.findByRole("form", { name: "Ask WHMCS" }));
    expect(form.getByText("203.0.113.5")).toBeInTheDocument();
    await expectAccessible(container);
    const write = (label: string, value: string) =>
      fireEvent.change(form.getByLabelText(label), { target: { value } });
    write("Address of WHMCS", "https://inside.example");
    write("Identifier", "id");
    write("Secret", "s3");
    fireEvent.click(form.getByRole("button", { name: "Ask for each client" }));
    expect(await form.findByText(/write the address/i)).toBeInTheDocument();
    write("Address of WHMCS", "https://billing.example");
    fireEvent.click(form.getByRole("checkbox"));
    words = {
      url: "https://billing.example",
      asking: true,
      clients: 60,
      asked: 31,
      same: { good: 31, all: 31 },
    };
    fireEvent.click(form.getByRole("button", { name: "Ask for each client" }));
    expect(await screen.findByText(/Asked for 31 of 60 clients/)).toBeInTheDocument();
    expect(calls).toContain("ask https://billing.example id s3 true");
    expect(screen.queryByRole("form", { name: "Ask WHMCS" })).not.toBeInTheDocument();
    words = {
      ...words,
      asking: false,
      asked: 40,
      gone: 1,
      same: { good: 38, all: 39 },
      askedAt: on("2026-12-30"),
      problem: "Somebody stopped it.",
    };
    const card = section("What WHMCS says itself");
    fireEvent.click(card.getByRole("button", { name: "Stop" }));
    expect(await card.findByText("It ended after 40 of 60 clients")).toBeInTheDocument();
    expect(calls).toContain("stop");
    expect(card.getByText(/^38 of 39 clients owe and have/)).toBeInTheDocument();
    expect(card.getByText(/^1 client is not there any more/)).toBeInTheDocument();
    expect(card.getByText(/The key is deleted. The dump is of/)).toBeInTheDocument();
    fireEvent.click(card.getByRole("button", { name: /^Show them/ }));
    await waitFor(() => expect(calls).toContain(`odds ${OldOddKind.SAID}`));
    await expectAccessible(container);
    fireEvent.click(card.getByRole("button", { name: "Ask again…" }));
    expect(card.getByLabelText("Address of WHMCS")).toHaveValue("https://billing.example");
    expect(card.getByLabelText("Secret")).toHaveValue("");
  });

  it("shows others what WHMCS says, without a key", async () => {
    const words = {
      url: "https://b.example",
      clients: 9,
      asked: 9,
      same: { good: 9, all: 9 },
      askedAt: on("2026-12-30"),
    };
    show({ book: { ...book, words } }, { canManage: false });
    await screen.findByText(/^9 of 9 clients/);
    const card = section("What WHMCS says itself");
    expect(card.queryByRole("button")).not.toBeInTheDocument();
    expect(card.getByText(/The key is deleted.$/)).toBeInTheDocument();
  });

  it("writes a report without names", async () => {
    const save = vi.spyOn(files, "saveText").mockImplementation(() => {});
    const { calls } = show({ book });
    fireEvent.click(await screen.findByRole("button", { name: "Write the report" }));
    expect(await screen.findByRole("region", { name: "The report" })).toHaveTextContent(
      "- Clients: 5",
    );
    expect(calls).toContain("report");
    fireEvent.click(screen.getByRole("button", { name: "Save it" }));
    expect(save).toHaveBeenCalledWith("whmcs.md", "- Clients: 5");
    save.mockRestore();
  });

  it("says when nothing is left to decide", async () => {
    show({ book: { ...book, open: {} } });
    expect(await screen.findByText(/All that would come has its place here/)).toBeInTheDocument();
    expect(section("What has to be decided").queryByRole("button")).not.toBeInTheDocument();
  });
});
