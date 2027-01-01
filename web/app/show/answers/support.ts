// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import {
  BesideService,
  DeskAiService,
  DeskService,
  HelpPageService,
  HelpService,
  MailboxService,
  type MyTicketSchema,
  NewsService,
  PageSubject,
  SetAsideReason,
  StatusService,
  SupportNumbersService,
  type Ticket,
  TicketMessageKind,
  type TicketMessageSchema,
  TicketSchema,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import { ago, customers, day, hour, minute, monthBack, planOf } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { down as broken } from "./hosting.ts";

type MessageInit = MessageInitShape<typeof TicketMessageSchema>;

const ticket = (
  id: string,
  number: number,
  customer: string,
  subject: string,
  topic: TicketTopic,
  state: TicketState,
  since: number,
  down = false,
): Ticket => {
  const c = customers.find((x) => x.id === customer);
  return create(TicketSchema, {
    id,
    number: String(number),
    subject,
    topic,
    state,
    customerId: customer,
    customerName: c?.name,
    askedBy: c?.owner,
    projectId: c?.project,
    about: `${customer}.example`,
    since: ago(since),
    createdAt: ago(since),
    changedAt: ago(since),
    lastMessageId: `${id}-1`,
    down,
  });
};

export const tickets: Ticket[] = [
  ticket(
    "t1",
    2041,
    "cafe-lumen",
    "My shop shows an error",
    TicketTopic.TROUBLE,
    TicketState.OPEN,
    24 * minute,
    true,
  ),
  ticket(
    "t2",
    2042,
    "bikes-of-westend",
    "Mail does not reach one customer",
    TicketTopic.TROUBLE,
    TicketState.OPEN,
    11 * minute,
  ),
  ticket(
    "t3",
    2043,
    "studio-kern",
    "Can we get a second bill address?",
    TicketTopic.BILLING,
    TicketState.OPEN,
    6 * minute,
  ),
  ticket(
    "t4",
    2038,
    "annas-tulips",
    "How do I add somebody from my shop?",
    TicketTopic.OTHER,
    TicketState.ANSWERED,
    day,
  ),
  ticket(
    "t5",
    1987,
    "annas-tulips",
    "Mail does not arrive",
    TicketTopic.TROUBLE,
    TicketState.CLOSED,
    8 * day,
  ),
];

const said: Record<string, MessageInit[]> = {
  t1: [
    {
      id: "t1-1",
      kind: TicketMessageKind.CUSTOMER,
      name: "Luca Conti",
      text: "Hello, since this morning my page is only white and says there was a critical error. I have changed nothing. People want to book tables for New Year’s Eve, please help!",
      at: ago(24 * minute),
    },
  ],
  t2: [
    {
      id: "t2-1",
      kind: TicketMessageKind.CUSTOMER,
      name: "Ines Vogel",
      text: "Good morning, one customer says she never got our answer. All others did. Can you see what happened to it?",
      at: ago(11 * minute),
    },
  ],
  t3: [
    {
      id: "t3-1",
      kind: TicketMessageKind.CUSTOMER,
      name: "Sofia Kern",
      text: "Hi, can we get a second address on our bills? It is for our office in Vienna.",
      at: ago(6 * minute),
    },
  ],
  t5: [
    {
      id: "t5-1",
      kind: TicketMessageKind.CUSTOMER,
      name: "Anna Berg",
      text: "One customer writes to me, and nothing comes.",
      at: ago(8 * day + hour),
    },
    {
      id: "t5-2",
      kind: TicketMessageKind.STAFF,
      name: "Jonas Falk",
      text: "Her provider had your address wrong. It comes now.",
      at: ago(8 * day),
      mine: true,
    },
  ],
  t4: [
    {
      id: "t4-1",
      kind: TicketMessageKind.CUSTOMER,
      name: "Anna Berg",
      text: "Lea starts with us on Monday. She is to write in the journal, and to look after orders@. But she should not see the bills. How do I do that?",
      at: ago(3 * day + 5 * hour),
    },
    {
      id: "t4-2",
      kind: TicketMessageKind.STAFF,
      name: "Jonas Falk",
      text: "Hello Anna,\n\nin the menu under People, choose “Let somebody in” and enter her address. With “Everything, but not the bills” she can do both.\n\nFor orders@ she needs no password of yours: open it under Email, and let her phone in with one of its own.",
      at: ago(day + 2 * hour),
      mine: true,
    },
    {
      id: "t4-3",
      kind: TicketMessageKind.CUSTOMER,
      name: "Anna Berg",
      text: "That works, thank you! She also wants to see the numbers of the shop. Where are they?",
      at: ago(day + 40 * minute),
    },
    {
      id: "t4-4",
      kind: TicketMessageKind.STAFF,
      name: "Jonas Falk",
      text: "In WordPress, under WooCommerce, Analytics.",
      at: ago(day),
      mine: true,
    },
  ],
};

const own = (): MessageInitShape<typeof MyTicketSchema>[] =>
  tickets
    .filter((t) => t.customerId === "annas-tulips")
    .map((t) => ({
      id: t.id,
      number: t.number,
      subject: t.subject,
      topic: t.topic,
      state: t.state,
      customer: "Annas Tulips",
      about: t.about,
      askedBy: "Anna Berg",
      projectId: t.id === "t4" ? t.projectId : "",
      mine: true,
      createdAt: t.createdAt,
      changedAt: t.changedAt,
    }));

const page = (slug: string, subject: PageSubject, title: string, begins: string) => ({
  slug,
  language: "en",
  subject,
  title,
  begins,
});

const helpPages = [
  page(
    "mail-on-a-phone",
    PageSubject.EMAIL,
    "Mail on a phone",
    "The address and its password are enough, and for an iPhone there is a code.",
  ),
  page(
    "mail-in-the-browser",
    PageSubject.EMAIL,
    "Reading mail in the browser",
    "At webmail and your domain, with the same password.",
  ),
  page(
    "mail-that-does-not-arrive",
    PageSubject.EMAIL,
    "A message that does not arrive",
    "How to see what became of a mail.",
  ),
  page(
    "going-back",
    PageSubject.SITES,
    "Going back to an earlier day",
    "For a site, a file or a mailbox.",
  ),
  page(
    "your-domain",
    PageSubject.DOMAINS,
    "Bring a domain that you have",
    "It can stay where it is, or move here.",
  ),
];

/** Those that wait for the host. */
export const open = () => tickets.filter((t) => t.state === TicketState.OPEN);

export function support(): Made[] {
  return [
    made(DeskService, {
      countTickets: () => ({ open: open().length, mine: 0, aside: 1 }),
      listTickets: (r) => ({
        tickets: tickets.filter(
          (t) =>
            (!r.customerId || t.customerId === r.customerId) && (!r.state || t.state === r.state),
        ),
      }),
      readTicket: (r) => {
        const t = tickets.find((x) => x.id === r.id);
        const c = customers.find((x) => x.id === t?.customerId);
        return {
          ticket: t,
          messages: said[r.id] ?? [],
          people: c ? [{ name: c.owner, email: c.email }] : [],
          emails: true,
          takers: [{ userId: "jonas", name: "Jonas Falk" }],
        };
      },
      answerTicket: (r) => {
        const t = tickets.find((x) => x.id === r.id);
        if (t) {
          t.state = r.close ? TicketState.CLOSED : TicketState.ANSWERED;
          t.lastMessageId = `${r.id}-${(said[r.id]?.length ?? 0) + 1}`;
          said[r.id]?.push({
            id: `${r.id}-${(said[r.id]?.length ?? 0) + 1}`,
            kind: TicketMessageKind.STAFF,
            name: "Jonas Falk",
            text: r.text,
            at: ago(0),
            mine: true,
          });
        }
        return {};
      },
      keepAnswer: () => ({}),
      noteTicket: (r) => {
        said[r.id]?.push({
          id: `${r.id}-${(said[r.id]?.length ?? 0) + 1}`,
          kind: TicketMessageKind.NOTE,
          name: "Jonas Falk",
          text: r.text,
          at: ago(0),
          mine: true,
        });
        return {};
      },
      takeTicket: (r) => {
        const t = tickets.find((x) => x.id === r.id);
        if (t) {
          t.takenById = r.userId;
          t.takenBy = r.userId ? "Jonas Falk" : "";
        }
        return {};
      },
      readDeskSettings: () => ({ settings: { offered: true, keepYears: 2 }, scanner: true }),
    }),
    made(BesideService, {
      readBesideJobs: () => ({}),
      listSavedAnswers: () => ({
        answers: [
          {
            id: "a1",
            name: "After a fault",
            language: "en",
            text: "Hello {name},\n\nyour site is up again. It was our fault, and we are sorry.",
          },
          {
            id: "a2",
            name: "A second bill address",
            language: "en",
            text: "Hello {name},\n\nyou can enter it under Bills, at “What your bills say”.",
          },
        ],
      }),
      readBeside: (r) => {
        const t = tickets.find((x) => x.id === r.ticketId);
        const c = customers.find((x) => x.id === t?.customerId);
        if (!c) return {};
        return {
          customerSince: ago(c.days * day),
          projects: [{ id: c.project, name: c.project, plan: planOf(c.plan).name }],
          troubles:
            c.id === "cafe-lumen" && broken.has("cafe-lumen-website")
              ? [
                  {
                    projectId: c.project,
                    project: c.project,
                    text: "cafe-lumen.example answers with an error (500).",
                    beganAt: ago(41 * minute),
                  },
                ]
              : [],
          domains: [{ id: `z-${c.id}`, name: `${c.id}.example`, expiresAt: ago(-200 * day) }],
        };
      },
    }),
    made(DeskAiService, { readDeskAi: () => ({ on: true }) }),
    made(MailboxService, {
      listSupportMailboxes: () => ({
        emails: true,
        mailboxes: [
          {
            id: "m1",
            address: "help@nordlicht.example",
            topic: TicketTopic.TROUBLE,
            host: "imap.nordlicht.example",
            port: 993,
            username: "help@nordlicht.example",
            visitedAt: ago(40_000),
            trialSentAt: ago(300 * day),
            trialCameAt: ago(300 * day - minute),
          },
        ],
      }),
      listSetAside: () => ({
        emails: [
          {
            id: "s1",
            sender: "win@prizes.example",
            subject: "You have won",
            reason: SetAsideReason.SPAM,
            text: "Dear friend, you were chosen out of a million.",
            cameAt: ago(5 * hour),
            here: true,
          },
        ],
      }),
      listRefusedSenders: () => ({}),
    }),
    made(HelpService, {
      readHelp: () => ({
        offered: true,
        host: "Nordlicht Hosting",
        address: "help@nordlicht.example",
        tickets: own().length,
        places: [
          {
            customerId: "annas-tulips",
            name: "Annas Tulips",
            projects: [{ id: "annas-tulips", name: "annas-tulips" }],
            domains: [{ id: "z-annas-tulips", name: "annas-tulips.example" }],
            bills: [{ id: "i1207", name: "N-2026-1207" }],
          },
        ],
      }),
      listMyTickets: () => ({ tickets: own() }),
      readMyTicket: (r) => ({
        ticket: own().find((t) => t.id === r.id),
        messages: (said[r.id] ?? []).map((m) => ({
          id: m.id,
          fromHost: m.kind === TicketMessageKind.STAFF,
          name: m.name,
          text: m.text,
          at: m.at,
        })),
      }),
      askForHelp: (r) => {
        const id = `t${tickets.length + 1}`;
        const next = ticket(id, 2050, "annas-tulips", r.subject, r.topic, TicketState.OPEN, 0);
        tickets.push(next);
        said[id] = [
          {
            id: `${id}-1`,
            kind: TicketMessageKind.CUSTOMER,
            name: "Anna Berg",
            text: r.text,
            at: ago(0),
          },
        ];
        return { id, number: "2050" };
      },
      answerMyTicket: (r) => {
        const t = tickets.find((x) => x.id === r.id);
        if (t) t.state = TicketState.OPEN;
        said[r.id]?.push({
          id: `${r.id}-${(said[r.id]?.length ?? 0) + 1}`,
          kind: TicketMessageKind.CUSTOMER,
          name: "Anna Berg",
          text: r.text,
          at: ago(0),
        });
        return { id: r.id };
      },
      closeMyTicket: (r) => {
        const t = tickets.find((x) => x.id === r.id);
        if (t) t.state = TicketState.CLOSED;
        return {};
      },
      rateMyTicket: () => ({}),
    }),
    made(HelpPageService, {
      listHelpPages: (r) => {
        const words = r.text
          .toLowerCase()
          .split(/\s+/)
          .filter((w) => w.length > 2);
        const fits = ({ title, begins }: (typeof helpPages)[number]) =>
          words.filter((w) => `${title} ${begins}`.toLowerCase().includes(w)).length;
        return {
          address: "https://my.nordlicht.example/help",
          pages:
            r.text === ""
              ? helpPages
              : helpPages.filter((p) => fits(p) > 0).sort((a, b) => fits(b) - fits(a)),
        };
      },
    }),
    made(StatusService, {
      readStatus: () => ({ shown: true, url: "https://status.nordlicht.example", now: ago(0) }),
    }),
    made(NewsService, {
      listNews: () => ({
        news: [
          {
            id: "n1",
            language: "en",
            title: "Servers get their updates on 6 January",
            text: "Between 2 and 4 in the morning, sites may be away for a minute.",
            shownFrom: ago(2 * day),
          },
          {
            id: "n2",
            language: "en",
            title: "Shops are a click away",
            text: "**Add a site** makes a shop now, too.",
            shownFrom: ago(40 * day),
          },
        ],
      }),
    }),
    made(SupportNumbersService, {
      readSupportNumbers: () => {
        const month = (i: number) => ({
          month: monthBack(11 - i),
          asked: 38 + ((i * 5) % 11),
          byEmail: 21,
          trouble: 19,
          billing: 9,
          other: 10,
          answered: 38,
          halfAnswered: (90 - i * 2) * 60,
          mostAnswered: (9 * hour) / 1000,
          halfDone: (5 * hour) / 1000,
          helped: 12,
          notHelped: 1,
        });
        return {
          months: Array.from({ length: 12 }, (_, i) => month(i)),
          year: { ...month(10), asked: 512, answered: 508, waiting: 3 },
        };
      },
    }),
  ];
}
