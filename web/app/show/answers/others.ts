// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  BrandService,
  DeliveryState,
  HookService,
  Level,
  type ListHooksResponseSchema,
  type ListProgramsResponseSchema,
  ProgramService,
} from "@innkeeper/api";
import { ago, customers, day, hour, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

const { SEE, CHANGE, ALL } = Level;

const areas = (
  [
    ["customers", "Customers", "Who they are, and their people", "remove them", ALL, 0],
    ["projects", "Projects", "What there is, and what it may use", "remove them", ALL, SEE],
    ["sites", "Sites", "Their addresses, and how they run", "remove them", ALL, ALL],
    ["dns", "DNS", "The records of domains", "remove a domain", ALL, ALL],
    ["backups", "Backups", "When there was one, and making one", "", CHANGE, CHANGE],
    ["bills", "Bills", "Bills and payments", "", SEE, 0],
  ] as const
).map(([id, name, about, all, most, mostInProject]) => ({
  id,
  name,
  about,
  all,
  most,
  mostInProject,
}));

/** What Jonas changes here, until the page is loaded anew. */
const now = {
  customersCan: true,
  shopOpen: false,
  programs: [
    {
      id: "p1",
      name: "Bookkeeping",
      may: [
        { area: "bills", level: SEE },
        { area: "customers", level: SEE },
      ],
      onlyFrom: ["192.0.2.44"],
      madeBy: "Jonas Falk",
      madeAt: ago(240 * day),
      keys: [
        {
          id: "k1",
          ending: "b9p3",
          madeAt: ago(240 * day),
          usedAt: ago(7 * hour),
          usedFrom: "192.0.2.44",
          endsAt: ago(-125 * day),
        },
      ],
    },
    {
      id: "p2",
      name: "Wall in the office",
      may: [{ area: "projects", level: SEE }],
      madeBy: "Mira Schulz",
      madeAt: ago(30 * day),
      stoppedAt: ago(3 * day),
      keys: [{ id: "k2", ending: "x77q", madeAt: ago(30 * day), endsAt: ago(-60 * day) }],
    },
  ] as NonNullable<MessageInitShape<typeof ListProgramsResponseSchema>["programs"]>,
  hooks: [
    {
      id: "h1",
      name: "Bookkeeping",
      url: "https://books.nordlicht.example/innkeeper",
      types: ["invoice.paid", "invoice.issued"],
      madeBy: "Jonas Falk",
      madeAt: ago(240 * day),
      workedAt: ago(7 * hour),
    },
  ] as NonNullable<MessageInitShape<typeof ListHooksResponseSchema>["hooks"]>,
};

/** Programs of others, who is told what happened, and the second name of the host. */
export const others = (): Made[] => [
  made(ProgramService, {
    listPrograms: ({ customerId, resellerId }) => ({
      areas,
      customersCan: now.customersCan,
      most: 20,
      url: "https://my.nordlicht.example/api/v1",
      programs: customerId || resellerId ? [] : now.programs,
      projects: [
        { id: "shop", name: "shop" },
        { id: "blog", name: "blog" },
      ],
    }),
    createProgram: ({ name, may, onlyFrom }) => {
      const program = {
        id: `p${now.programs.length + 1}`,
        name,
        may,
        onlyFrom,
        madeBy: "Jonas Falk",
        madeAt: ago(0),
        keys: [{ id: "new", ending: "n3w1", madeAt: ago(0), endsAt: ago(-365 * day) }],
      };
      now.programs = [...now.programs, program];
      return { program, key: "ikp_not-a-real-key_n3w1" };
    },
    removeProgram: ({ id }) => {
      now.programs = now.programs.filter((p) => p.id !== id);
      return {};
    },
    setCustomersPrograms: ({ can }) => {
      now.customersCan = can;
      return {};
    },
  }),
  made(HookService, {
    listHooks: () => ({
      hooks: now.hooks,
      most: 10,
      types: [
        { id: "invoice.paid", about: "A bill is paid" },
        { id: "invoice.issued", about: "A bill is written" },
        { id: "customer.created", about: "There is a new customer" },
      ],
    }),
    tryHook: () => ({ delivery: { state: DeliveryState.DONE, status: 204, tookMs: 84 } }),
    listDeliveries: () => ({
      deliveries: [
        {
          id: "d1",
          state: DeliveryState.DONE,
          status: 204,
          tries: 1,
          triedAt: ago(7 * hour),
          event: { type: "invoice.paid", timestamp: ago(7 * hour) },
          body: '{"type":"invoice.paid","data":{"invoice_id":"i4711"}}',
        },
      ],
    }),
  }),
  made(BrandService, {
    listBrands: () => ({
      brands: [
        {
          id: "nordlicht",
          first: true,
          name: "Nordlicht Hosting",
          host: "my.nordlicht.example",
          url: "https://my.nordlicht.example",
          customers: customers.length,
          people: customers.length + 3,
          leadsHere: true,
          shopOpen: true,
          email: "help@nordlicht.example",
        },
        {
          id: "ostwind",
          name: "Ostwind Webspace",
          host: "kunden.ostwind.example",
          url: "https://kunden.ostwind.example",
          email: "moin@ostwind.example",
          found: ["192.0.2.80"],
          records: [
            { name: "kunden.ostwind.example", type: "A", value: "203.0.113.10" },
            { name: "kunden.ostwind.example", type: "AAAA", value: "2001:db8:4::10" },
          ],
          lookedAt: ago(20 * minute),
          face: { name: "Ostwind Webspace", color: "#1A5FB4", saysInnkeeper: true },
          sender: { address: "moin@ostwind.example", sentAt: ago(2 * day) },
          shopOpen: now.shopOpen,
        },
      ],
    }),
    tryColor: ({ color }) => ({
      color,
      light: {
        primary: color,
        primaryHover: "#154B8E",
        onPrimary: "#FFFFFF",
        primaryText: color,
        primarySoft: "#E4EEFC",
        focus: color,
      },
      dark: {
        primary: "#6EA4E8",
        primaryHover: "#8DB8EE",
        onPrimary: "#0B1B2E",
        primaryText: "#8DB8EE",
        primarySoft: "#16304F",
        focus: "#8DB8EE",
      },
    }),
    openShop: ({ open }) => {
      now.shopOpen = open;
      return {};
    },
  }),
];
