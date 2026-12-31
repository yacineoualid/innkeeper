// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import {
  BesideService,
  DeskService,
  HelpPageService,
  HelpService,
  type MyTicketSchema,
  PageSubject,
  SupportNumbersService,
  type Ticket,
  TicketMessageKind,
  type TicketMessageSchema,
  TicketSchema,
  TicketState,
  TicketTopic,
} from "@innkeeper/api";
import { ago, customers, day, hour, minute, monthBack } from "../house.ts";
import { type Made, made } from "../transport.ts";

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
  t4: [
    {
      id: "t4-1",
      kind: TicketMessageKind.CUSTOMER,
      name: "Anna Berg",
      text: "How do I add somebody from my shop?",
      at: ago(day + 28 * minute),
    },
    {
      id: "t4-2",
      kind: TicketMessageKind.STAFF,
      name: "Jonas Falk",
      text: "Open People, then Invite. You choose what they may do.",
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
      mine: true,
      createdAt: t.createdAt,
      changedAt: t.changedAt,
    }));

/** Those that wait for the host. */
export const open = () => tickets.filter((t) => t.state === TicketState.OPEN);

export function support(): Made[] {
  return [
    made(DeskService, {
      countTickets: () => ({ open: open().length, mine: 0, aside: 0 }),
      listTickets: () => ({ tickets }),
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
      readDeskSettings: () => ({ settings: {} }),
    }),
    made(BesideService, {
      readBeside: (r) => {
        const t = tickets.find((x) => x.id === r.ticketId);
        const c = customers.find((x) => x.id === t?.customerId);
        if (!c) return {};
        return {
          customerSince: ago(c.days * day),
          projects: [{ id: c.project, name: c.project, plan: c.plan }],
          troubles:
            c.id === "cafe-lumen"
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
    }),
    made(HelpPageService, {
      listHelpPages: () => ({
        address: "https://my.nordlicht.example/help",
        pages: [
          {
            slug: "mail-on-a-phone",
            language: "en",
            subject: PageSubject.EMAIL,
            title: "How to set up mail on a phone",
            begins: "You need the address, its password and two names.",
          },
          {
            slug: "your-domain",
            language: "en",
            subject: PageSubject.DOMAINS,
            title: "Bring a domain that you have",
            begins: "It can stay where it is, or move here.",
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
