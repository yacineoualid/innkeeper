// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListOldClientsResponseSchema,
  ListOldMoversResponseSchema,
  OldBillingService,
  OldCard,
  OldClientsShown,
  OldLetterState,
  OldLetterTo,
  OldMoverState,
  OldNeedKind,
  OldWord,
  ReadOldBillingResponseSchema,
  type ReadOldMoveResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { OldBillingPage } from "./OldBillingPage.tsx";

type Day = MessageInitShape<typeof ReadOldMoveResponseSchema>;

const at = (time: string) => timestampFromDate(new Date(time));

const { SELLER, READ, KNOWN, PRODUCTS, STOPPED, LAST } = OldNeedKind;
const needs = (open: Partial<Record<OldNeedKind, string>> = {}) =>
  [SELLER, READ, KNOWN, PRODUCTS, STOPPED, LAST].map((kind) => ({
    kind,
    done: !open[kind],
    text: open[kind] ?? "",
  }));

/** Before anybody comes, and with all done but what WHMCS itself needs. */
const before: Day = {
  needs: needs({
    [STOPPED]: "Say that WHMCS writes no bills any more.",
    [LAST]: "It comes after that.",
  }),
  ready: 3,
  brands: [{ id: "b1", name: "Ada" }],
};

const stopped = { stoppedAt: at("2026-12-30T08:00:00Z"), stoppedBy: "Ada" };
const ready: Day = { ...before, ...stopped, needs: needs(), sentAt: at("2026-12-30T08:20:00Z") };

const cards = { clients: 3, unasked: 3 };
const letters = { unwritten: 3, canSend: true };
const here: Day = { ...ready, ready: 0, here: 3, cards, letters };

const john = { number: 12n, name: "John Smith", email: "john@shoes.example", word: OldWord.COMES };
const ada = { number: 40n, name: "Ada Lace", email: "ada@lace.example", word: OldWord.COMES };

const movers = [
  {
    number: 12n,
    name: "John Smith",
    state: OldMoverState.HERE,
    customerId: "c12",
    cameAt: at("2026-12-30T09:00:00Z"),
    card: OldCard.KEPT,
    letter: OldLetterState.SENT,
    letterAt: at("2026-12-30T10:00:00Z"),
    letterTo: ["john@shoes.example"],
  },
  {
    number: 13n,
    state: OldMoverState.HERE,
    customerName: "The Baker",
    customerId: "c13",
    getsIn: true,
  },
  {
    number: 14n,
    name: "Nobody",
    state: OldMoverState.HERE,
    letter: OldLetterState.FAILED,
    letterProblem: "The relay does not know this address.",
  },
  { number: 15n, name: "Late", state: OldMoverState.FAILED, problem: "Their server is away." },
  { number: 16n, name: "Gone", state: OldMoverState.BACK },
];

function show(
  day: Day | (() => Day),
  {
    canManage = true,
    book = true,
    refuse = "",
    reading = () => false,
  }: { canManage?: boolean; book?: boolean; refuse?: string; reading?: () => boolean } = {},
) {
  const calls: string[] = [];
  const say = (what: string) => {
    calls.push(what);
    if (refuse) throw new ConnectError(refuse, Code.FailedPrecondition);
    return {};
  };
  const view = renderWithApi(
    <StepUpProvider>
      <OldBillingPage canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, { role: "owner" });
      service(OldBillingService, {
        readOldBilling: () =>
          create(ReadOldBillingResponseSchema, {
            from: ["203.0.113.5"],
            reading: reading(),
            book: book ? { version: "9.0.11", clients: 3, coming: 3, open: {} } : undefined,
          }),
        readOldMove: () => (typeof day === "function" ? day() : day),
        listOldClients: (r) => {
          calls.push(`list ${r.shown} ${r.search}`);
          const clients = [john, ada].filter((c) => c.name.includes(r.search));
          return create(ListOldClientsResponseSchema, { clients, all: r.search ? 1 : 60 });
        },
        listOldMovers: (r) =>
          create(ListOldMoversResponseSchema, {
            movers: movers.filter((m) => !r.state || m.state === r.state),
            next: r.after === 0n && !r.state ? 16n : 0n,
          }),
        sayOldStopped: (r) => say(`stopped ${r.stopped}`),
        moveOldClients: (r) =>
          say(`move ${r.numbers.join(" ")} all ${r.all} ${r.brandId} even so ${r.evenSo}`),
        stopMovingOldClients: () => say("stop moving"),
        takeOldClientBack: (r) => say(`back ${r.number}`),
        askOldCards: (r) => say(`cards ${r.url} ${r.identifier} ${r.secret} ${r.inside}`),
        stopAskingOldCards: () => say("stop asking"),
        readOldLetter: (r) => {
          calls.push(`read ${r.number} ${r.note}`);
          return {
            subject: "Ada: a new address",
            text: `Hello,\n\n${r.note}`,
            to: ["john@shoes.example"],
          };
        },
        writeToOldClients: (r) => say(`write ${r.numbers.join(" ")} ${r.to} ${r.note}`),
        stopWritingToOldClients: () => say("stop writing"),
      });
    }),
  );
  return { calls, ...view };
}

const move = async () => fireEvent.click(await screen.findByRole("radio", { name: "The move" }));
const section = (name: string) =>
  within(screen.getByRole("heading", { name }).closest("section") as HTMLElement);
const button = (name: string) => screen.getByRole("button", { name });
const dialog = async () => within(await screen.findByRole("dialog"));

describe("the day on which the clients of a WHMCS come", () => {
  it("leads through what comes before", async () => {
    const { calls, container } = show({
      ...before,
      needs: needs({
        [SELLER]: "Say who sells, with an address, under Seller and taxes.",
        [PRODUCTS]: "Say what each product becomes here.",
        [STOPPED]: "Say that WHMCS writes no bills any more.",
        [LAST]: "It comes after that.",
      }),
    });
    // Until something was begun, the page shows the try.
    expect(await screen.findByRole("heading", { name: "Clients" })).toBeVisible();
    await move();
    expect(screen.queryByRole("heading", { name: "Clients" })).toBeNull();
    const steps = section("Before anybody comes").getAllByRole("listitem");
    expect(steps.map((s) => s.textContent?.includes("Done"))).toEqual([
      false,
      true,
      true,
      false,
      false,
      false,
    ]);
    expect(within(steps[0] as HTMLElement).getByRole("link", { name: "Seller" })).toHaveAttribute(
      "href",
      "/console/sales/seller",
    );
    expect(steps[5]).toHaveTextContent("It comes after that.");
    // Nobody can come yet.
    expect(section("Who comes").getByText(/As soon as all of the above is done/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Bring/ })).toBeNull();
    // Both have to be done, and somebody has to say so.
    expect(button("WHMCS is stopped")).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: /cron\.php/ }));
    expect(button("WHMCS is stopped")).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: /maintenance mode/ }));
    fireEvent.click(button("WHMCS is stopped"));
    await waitFor(() => expect(calls).toContain("stopped true"));
    await expectAccessible(container);
    fireEvent.click(button("Show the products"));
    expect(await screen.findByRole("heading", { name: "Clients" })).toBeVisible();
  });

  it("hears of it when the last dump was read", async () => {
    let [reading, day] = [
      true,
      { ...before, ...stopped, needs: needs({ [LAST]: "Send it once more." }) },
    ];
    show(() => day, { reading: () => reading });
    expect(await screen.findByText("Send it once more.")).toBeVisible();
    [reading, day] = [false, ready as typeof day];
    expect(await screen.findByText(/^It came on/, {}, { timeout: 5_000 })).toBeVisible();
  });

  it("says since when WHMCS is stopped, and lets it run again only while nobody is here", async () => {
    const { calls, unmount } = show(ready);
    expect(await screen.findByText(/says Ada\. From then on nobody is billed/)).toBeVisible();
    expect(screen.getByText(/It came on/)).toBeVisible();
    fireEvent.click(button("It runs again"));
    await waitFor(() => expect(calls).toContain("stopped false"));
    unmount();
    show(here);
    expect(await screen.findByText(/says Ada\./)).toBeVisible();
    expect(screen.queryByRole("button", { name: "It runs again" })).toBeNull();
  });

  it("brings those who were chosen, after a question", async () => {
    const { calls, container } = show(ready);
    const who = async (name: string) =>
      fireEvent.click(await screen.findByRole("checkbox", { name }));
    expect(await screen.findByText("60 can come. Search to find the others.")).toBeVisible();
    expect(calls).toContain(`list ${OldClientsShown.READY} `);
    expect(button("Bring them…")).toBeDisabled();
    await who("John Smith");
    expect(button("Bring this client…")).toBeEnabled();
    // Whoever is chosen stays in the list, whatever is looked for.
    fireEvent.change(screen.getByRole("searchbox", { name: "Find a client who can come" }), {
      target: { value: "Lace" },
    });
    await waitFor(() => expect(calls).toContain(`list ${OldClientsShown.READY} Lace`));
    await waitFor(() => expect(screen.getAllByRole("checkbox")).toHaveLength(2));
    expect(screen.getByRole("checkbox", { name: "John Smith" })).toBeChecked();
    await who("Ada Lace");
    await expectAccessible(container);
    fireEvent.click(button("Bring 2 clients…"));
    const d = await dialog();
    expect(d.getByText(/No email goes out/)).toBeVisible();
    expect(calls.some((c) => c.startsWith("move"))).toBe(false);
    fireEvent.click(d.getByRole("button", { name: "Bring all 2" }));
    await waitFor(() => expect(calls).toContain("move 12 40 all false  even so false"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(button("Bring them…")).toBeDisabled();
  });

  it("brings all, for a brand, once somebody has compared the sums", async () => {
    const { calls } = show({
      ...ready,
      needs: needs({ [KNOWN]: "We do not understand how WHMCS reckons." }),
      brands: [
        { id: "b1", name: "Ada" },
        { id: "b2", name: "Blue", host: "blue.example" },
      ],
      renewalsOn: true,
      undecided: 2,
    });
    fireEvent.click(await screen.findByRole("radio", { name: "All 3 who can come" }));
    fireEvent.change(screen.getByRole("combobox", { name: /brand of new customers/ }), {
      target: { value: "b2" },
    });
    expect(screen.getByText(/writes this firm's bills by itself already/)).toBeVisible();
    expect(button("Bring 3 clients…")).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: /I have compared the sums/ }));
    fireEvent.click(button("Bring 3 clients…"));
    fireEvent.click((await dialog()).getByRole("button", { name: "Bring all 3" }));
    await waitFor(() => expect(calls).toContain("move  all true b2 even so true"));
    expect(screen.getByText(/Of 2 clients something is to be decided/)).toBeVisible();
    fireEvent.click(button("Show them"));
    expect(await screen.findByRole("heading", { name: "Clients" })).toBeVisible();
  });

  it("says why they cannot come, and names the domains that end soon", async () => {
    const { calls } = show(
      {
        ...ready,
        allSoon: 2,
        soon: [
          {
            number: 40n,
            name: "Ada Lace",
            domain: "lace.example",
            endsAt: at("2027-01-05T12:00:00Z"),
          },
        ],
      },
      { refuse: "WHMCS has written a bill since" },
    );
    expect(await screen.findByText("2 domains end within 30 days")).toBeVisible();
    expect(screen.getByRole("list", { name: "Domains that end soon" })).toHaveTextContent(
      "lace.example of Ada Lace, on",
    );
    fireEvent.click(button("Choose these clients"));
    fireEvent.click(button("Bring this client…"));
    const d = await dialog();
    fireEvent.click(d.getByRole("button", { name: "Bring them" }));
    expect(await d.findByText(/WHMCS has written a bill since/)).toBeVisible();
    expect(calls).toContain("move 40 all false  even so false");
  });

  it("lists who is here, and takes them back", async () => {
    const { calls, container } = show({
      ...here,
      waiting: 2,
      failed: 1,
      back: 1,
      late: [
        {
          number: 12n,
          domain: "shoes.example",
          customerName: "John Smith",
          text: "The registrar does not answer.",
        },
      ],
    });
    const list = await screen.findByRole("list", { name: "Who is here" });
    const [first, second, third, fourth, fifth] = within(list).getAllByRole("listitem");
    expect(first).toHaveTextContent(/Client 12 · since .* · pays with their card/);
    expect(first).toHaveTextContent(
      /Written to on .*, at john@shoes\.example\. They have not come in yet\./,
    );
    expect(within(first as HTMLElement).getByRole("link", { name: "John Smith" })).toHaveAttribute(
      "href",
      "/console/customers/c12",
    );
    expect(second).toHaveTextContent("The BakerIs here");
    expect(second).toHaveTextContent("They have a passkey here.");
    expect(third).toHaveTextContent(
      "The letter did not get through: The relay does not know this address.",
    );
    expect(fourth).toHaveTextContent("Did not work");
    expect(fourth).toHaveTextContent("Their server is away.");
    expect(within(fourth as HTMLElement).queryByRole("button")).toBeNull();
    expect(fifth).toHaveTextContent("Went back");
    expect(screen.getByRole("list", { name: "Domains that are not here yet" })).toHaveTextContent(
      "shoes.example of John Smith: The registrar does not answer.",
    );
    await expectAccessible(container);
    fireEvent.click(section("Who is here").getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(calls).toContain("stop moving"));
    fireEvent.click(button("The next ones"));
    fireEvent.click(await screen.findByRole("button", { name: "The ones before" }));
    fireEvent.click(screen.getByRole("radio", { name: "Did not work (1)" }));
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(1));
    fireEvent.click(screen.getByRole("radio", { name: "All" }));
    fireEvent.click(await screen.findByRole("button", { name: "Take back: John Smith" }));
    fireEvent.click((await dialog()).getByRole("button", { name: "Take them back" }));
    await waitFor(() => expect(calls).toContain("back 12"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says why somebody cannot go back", async () => {
    show(here, { refuse: "something has been booked for them here" });
    fireEvent.click(await screen.findByRole("button", { name: "Take back: The Baker" }));
    const d = await dialog();
    fireEvent.click(d.getByRole("button", { name: "Take them back" }));
    expect(await d.findByText(/Something has been booked/)).toBeVisible();
  });

  it("asks for their cards, and says what came of it", async () => {
    const { calls, unmount } = show(here);
    const form = within(
      await screen.findByRole("form", { name: "Ask WHMCS for cards", hidden: true }),
    );
    expect(form.getByText("GetPayMethods")).toBeInTheDocument();
    const fill = (label: string, value: string) =>
      fireEvent.change(form.getByLabelText(label), { target: { value } });
    fill("Address of WHMCS", "https://billing.ada.example");
    fill("Identifier", "id");
    fill("Secret", "very-secret");
    fireEvent.click(form.getByRole("button", { name: "Ask for their cards", hidden: true }));
    await waitFor(() =>
      expect(calls).toContain("cards https://billing.ada.example id very-secret false"),
    );
    unmount();

    const asked = {
      url: "https://billing.ada.example",
      clients: 9,
      askedAt: at("2026-12-30T11:00:00Z"),
    };
    const done = show({
      ...here,
      cards: {
        ...asked,
        unasked: 1,
        kept: 2,
        none: 1,
        elsewhere: 1,
        gone: 2,
        taken: 1,
        there: 1,
        problem: "Stripe does not answer.",
      },
    });
    const list = await screen.findByRole("list", { name: "What became of the cards" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual([
      "2 pay with their cards here.",
      "1 had another way to pay here already.",
      "1 has saved no card.",
      "1 has theirs at another service than Stripe, or in WHMCS itself.",
      "2 have one that Stripe does not have any more, or that has run out.",
      "1 has one with which another customer pays here.",
    ]);
    expect(screen.getByText("Stripe does not answer.")).toBeVisible();
    expect(screen.getByText(/Of 1 client nobody has asked yet/)).toBeVisible();
    await expectAccessible(done.container);
    fireEvent.click(button("Ask again…"));
    expect(screen.getByRole("textbox", { name: "Address of WHMCS" })).toHaveValue(asked.url);
    done.unmount();

    const going = show({ ...here, cards: { ...asked, unasked: 4, asking: true } });
    expect(await screen.findByText(/Asked for 5 of 9 clients/)).toBeVisible();
    fireEvent.click(section("Their cards").getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(going.calls).toContain("stop asking"));
  });

  it("shows a letter, and sends it to one, to all, and again", async () => {
    const { calls, container } = show({
      ...here,
      letters: {
        unwritten: 38,
        sent: 4,
        failed: 2,
        silent: 3,
        note: "We are closed on Monday.",
        canSend: true,
      },
    });
    const note = await screen.findByRole("textbox", { name: "What you want to say besides" });
    expect(note).toHaveValue("We are closed on Monday.");
    expect(screen.getByRole("list", { name: "Letters" })).toHaveTextContent(
      "38 customers without a letter.4 customers with one.3 customers with one who have not come in yet.2 customers whom it did not reach.",
    );
    expect(screen.getByText(/about 4 minutes/)).toBeVisible();
    fireEvent.change(note, { target: { value: "Hello again." } });
    await expectAccessible(container);
    fireEvent.click(button("Read one first…"));
    const d = await dialog();
    expect(await d.findByText("Ada: a new address")).toBeVisible();
    expect(d.getByText("It goes to john@shoes.example.")).toBeVisible();
    expect(calls).toContain("read 12 Hello again.");
    fireEvent.click(d.getByRole("button", { name: "Send it" }));
    await waitFor(() =>
      expect(calls).toContain(`write 12 ${OldLetterTo.UNSPECIFIED} Hello again.`),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(button("Letter: The Baker"));
    expect((await dialog()).getByText("Letter to The Baker")).toBeVisible();
    await waitFor(() => expect(calls).toContain("read 13 Hello again."));
    fireEvent.click((await dialog()).getAllByRole("button", { name: "Close" })[0] as HTMLElement);
    fireEvent.click(button("Write to 40 customers"));
    await waitFor(() => expect(calls).toContain(`write  ${OldLetterTo.UNWRITTEN} Hello again.`));
    fireEvent.click(button("Write again to those who have not come"));
    await waitFor(() => expect(calls).toContain(`write  ${OldLetterTo.SILENT} Hello again.`));
  });

  it("says that letters go out, and what they need", async () => {
    const going = show({ ...here, letters: { waiting: 2, sent: 1, canSend: true } });
    expect(await screen.findByText(/2 letters go out, about ten a minute/)).toBeVisible();
    fireEvent.click(section("The letter").getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(going.calls).toContain("stop writing"));
    going.unmount();
    show({ ...here, letters: { unwritten: 3 } });
    expect(await screen.findByText(/There is no email relay yet/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Write to/ })).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "Letter: John Smith" }));
    const d = await dialog();
    expect(await d.findByText("Ada: a new address")).toBeVisible();
    expect(d.queryByRole("button", { name: "Send it" })).toBeNull();
  });

  it("says who writes the bills now", async () => {
    const off = show(here);
    expect(await screen.findByText(/Nobody writes bills just now/)).toBeVisible();
    expect(section("The first bills").getByRole("link", { name: "Renewals" })).toHaveAttribute(
      "href",
      "/console/sales/renewals",
    );
    off.unmount();
    show({ ...here, renewalsOn: true });
    expect(await screen.findByText(/writes this firm's bills by itself, each one/)).toBeVisible();
  });

  it("remembers who is here when what was read is gone, and changes nothing for a reader", async () => {
    const gone = show({ ...here, needs: needs({ [READ]: "Nothing was read." }) }, { book: false });
    expect(await screen.findByRole("list", { name: "Who is here" })).toBeVisible();
    expect(screen.queryByRole("heading", { name: "Who comes" })).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "The try" }));
    expect(await screen.findByText("What was read of WHMCS is deleted.")).toBeVisible();
    gone.unmount();

    show(
      {
        ...here,
        waiting: 1,
        cards: { ...cards, asking: true, url: "x" },
        letters: { ...letters, waiting: 1 },
      },
      { canManage: false },
    );
    expect(await screen.findByRole("list", { name: "Who is here" })).toBeVisible();
    for (const name of [/^Stop/, /^Take/, /^Letter/, /^Write/, /^Bring/, /runs again/]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
  });
});
