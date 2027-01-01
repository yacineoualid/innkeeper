// SPDX-License-Identifier: AGPL-3.0-only

import {
  BankMatch,
  BankService,
  CancellationService,
  FraudService,
  GatewayService,
  PriceChangeService,
} from "@innkeeper/api";
import { ago, day, dayIn, euro, slug } from "../house.ts";
import { type Made, made } from "../transport.ts";

/** Who paid, what they wrote, how much, which bill of whom it is, and why one thinks so. */
type Came = [
  payer: string,
  text: string,
  cents: number,
  number: string,
  customer: string,
  match?: BankMatch,
];

const clear: Came[] = [
  ["Studio Kern", "N-2026-1198", 2400, "N-2026-1198", "Studio Kern", BankMatch.NUMBER],
  ["WEINGUT HALL GBR", "rf18n261196", 1200, "N-2026-1196", "Weingut Hall", BankMatch.REFERENCE],
  ["Elena Rossi", "Rechnung 1179 Olive", 1200, "N-2026-1179", "Olive and Salt", BankMatch.NUMBER],
  ["Kita Sonnenhof e.V.", "N 2026 1175", 600, "N-2026-1175", "Kita Sonnenhof", BankMatch.NUMBER],
  ["Petra Lang", "N-2026-1209 DANKE", 600, "N-2026-1209", "Kita Sonnenhof", BankMatch.NUMBER],
];
const odd: Came[] = [
  ["LAB FORTY LLC", "N-2026-1188 thanks", 14_000, "N-2026-1188", "Lab Forty", BankMatch.NUMBER],
  ["M. Ashby", "books", 1200, "N-2026-1190", "Harbour Books", BankMatch.AMOUNT],
  ["Finanzamt Frankfurt", "Erstattung 11/2026", 81_200, "", ""],
];
/** What is owed for a bill, if that is another sum than what came. */
const owes: Record<string, number> = { "N-2026-1188": 14_400 };

const gone = new Set<string>();

/** What came to the bank and through the payment service, and what waits with what renews. */
export function owed(): Made[] {
  const entry = ([payer, text, cents, number, customer, match]: Came, certain: boolean) => ({
    id: `e-${payer}`,
    bookedOn: dayIn(-2),
    amount: euro(cents),
    payer,
    text,
    customerId: slug(customer),
    customerName: customer,
    invoiceId: number && `i${number.slice(-4)}`,
    invoiceNumber: number,
    match,
    certain,
    owed: number ? euro(owes[number] ?? cents) : undefined,
  });
  return [
    made(BankService, {
      listBankEntries: () => {
        const entries = [
          ...odd.map((c) => entry(c, false)),
          ...clear.map((c) => entry(c, true)),
        ].filter((e) => !gone.has(e.id));
        return { entries, all: entries.length };
      },
      bookBankEntries: (r) => {
        for (const b of r.bookings) gone.add(b.entryId);
        return { booked: r.bookings.length };
      },
      setAsideBankEntries: (r) => {
        for (const id of r.entryIds) gone.add(id);
        return { setAside: r.entryIds.length };
      },
    }),
    made(GatewayService, {
      readGateway: () => ({
        gateway: {
          service: "stripe",
          accountId: "acct_1NordlichtMade",
          accountName: "Nordlicht Hosting",
          real: true,
          publicKey: "pk_live_made_up",
          keyHint: "7Qx2",
          connectedAt: ago(380 * day),
          checkedAt: ago(day / 12),
        },
        rights: [],
      }),
      readGatewayMoney: () => ({
        askedAt: ago(day / 48),
        balances: [{ has: euro(41_280), books: euro(41_280) }],
        payouts: [
          {
            payoutId: "po_1MadeUp3",
            arrivesOn: dayIn(-3),
            amount: euro(184_310),
            inBank: true,
            partsKnown: true,
            fits: true,
            payments: euro(188_400),
            refunds: euro(-1200),
            disputes: euro(0),
            fees: euro(-2890),
            elsewhere: euro(0),
          },
        ],
      }),
    }),
    made(FraudService, { listFraudWarnings: () => ({}) }),
    made(CancellationService, { listCancellations: () => ({}) }),
    made(PriceChangeService, { listPriceChanges: () => ({}) }),
  ];
}
