// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  DomainRenewal,
  Period,
  RegistrarKind,
  RegistrarService,
  type SoldDomainSchema,
  SoldDomainService,
  SoldDomainState,
  type TldSchema,
  TldService,
} from "@innkeeper/api";
import { ago, customers, day, euro } from "../house.ts";
import { type Made, made } from "../transport.ts";

const year = 365;

/** A domain that a customer has here, and for how many days it is theirs still. */
function theirs(
  customerId: string,
  name: string,
  days: number,
  more: MessageInitShape<typeof SoldDomainSchema> = {},
): MessageInitShape<typeof SoldDomainSchema> {
  return {
    id: name,
    name,
    customerId,
    customerName: customers.find((c) => c.id === customerId)?.name,
    projectId: customerId,
    projectName: customerId,
    state: SoldDomainState.ACTIVE,
    registrar: RegistrarKind.OPENPROVIDER,
    orderedAt: ago((year - days) * day),
    endsAt: ago(-days * day),
    renewal: DomainRenewal.RENEWS,
    ...more,
  };
}

/** An ending: what a year costs the host, and what it costs the customer. */
const ending = (
  name: string,
  cost: number,
  price: number,
  domains: number,
): MessageInitShape<typeof TldSchema> => ({
  id: name,
  name,
  onSale: price > 0,
  registrarId: "r1",
  prices: price
    ? [{ id: `price-${name}`, period: Period.YEAR, amount: euro(price), taxIncluded: true }]
    : [],
  costs: {
    register: euro(cost),
    renew: euro(cost),
    move: euro(cost),
    yearHere: euro(cost),
    lookedAt: ago(day / 3),
  },
  left: price ? euro(Math.round(price / 1.19) - cost) : undefined,
  earlyDays: 30,
  restoreDays: 30,
  signs: true,
  domains,
});

/** The domains that the host sells: with whom, which endings, and who has one. */
export const names = (): Made[] => [
  made(RegistrarService, {
    listRegistrars: () => ({
      registrars: [
        {
          id: "r1",
          kind: RegistrarKind.OPENPROVIDER,
          accountId: "204417",
          accountName: "Nordlicht Hosting",
          username: "nordlicht",
          balance: euro(8450),
          connectedAt: ago(900 * day),
          checkedAt: ago(0),
          renews: 4,
          renewsFor: euro(3920),
        },
      ],
    }),
  }),
  made(TldService, {
    listTlds: () => ({
      currency: "EUR",
      nameServers: true,
      tlds: [
        ending("com", 1046, 1690, 38),
        ending("de", 612, 1190, 21),
        ending("eu", 655, 1290, 6),
        ending("shop", 3120, 0, 0),
      ],
    }),
  }),
  made(SoldDomainService, {
    listSoldDomains: () => ({
      renewUnpaid: true,
      domains: [
        theirs("annas-tulips", "annas-tulips.example", 212),
        theirs("harbour-books", "harbour-books.example", 9, {
          renewal: DomainRenewal.UNPAID,
          billId: "late-1",
          billNumber: "N-1190",
        }),
        theirs("northside-yoga", "northside-yoga.example", 130),
        theirs("studio-kern", "studio-kern.example", 300),
      ],
    }),
    listUnsoldDomains: () => ({
      lookedAt: ago(day / 2),
      domains: [
        {
          registrarId: "r1",
          name: "nordlicht-hosting.example",
          registrar: RegistrarKind.OPENPROVIDER,
          endsAt: ago(-80 * day),
          own: true,
        },
      ],
    }),
  }),
];
