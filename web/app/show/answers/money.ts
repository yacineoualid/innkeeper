// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { type Timestamp, timestampDate, timestampMs } from "@bufbuild/protobuf/wkt";
import {
  AgainService,
  AheadService,
  BillingSettingsService,
  BuyerService,
  ChangeService,
  ConsentKind,
  DomainFree,
  EndingRule,
  EndingService,
  InvoiceKind,
  type InvoiceSchema,
  InvoiceService,
  InvoiceState,
  type LateBillSchema,
  LateService,
  LateStep,
  LateWait,
  LeavingWay,
  LimitKind,
  MovementKind,
  NeedKind,
  NumbersService,
  OldBillsService,
  OrderMoney,
  type OrderSchema,
  OrderService,
  OrderState,
  PaymentMethod,
  PaymentService,
  Period,
  ProductKind,
  type ProductSchema,
  ProductService,
  RenewalService,
  SaleKind,
  SellerService,
  Shelf,
  ShopLooks,
  SubscriptionService,
  UnwelcomeKind,
  VoucherKind,
  VoucherService,
  WayService,
} from "@innkeeper/api";
import {
  ago,
  type CustomerOfHouse,
  customers,
  day,
  dayIn,
  euro,
  hour,
  limitsOf,
  monthBack,
  planOf,
  plans,
  withTax,
} from "../house.ts";
import { type Made, made } from "../transport.ts";
import { owned } from "./domains.ts";

const anna = customers[0] as CustomerOfHouse;

/** The endings that are on sale, with what a year costs. */
const endings: [ending: string, cents: number][] = [
  ["example", 1490],
  ["shop", 3400],
  ["eu", 990],
];
/** Names that somebody has already. */
const taken = ["tulip-fair.example", "annas-tulips.example"];

/** What somebody ended, as "s-annas-tulips", and its last day. */
const ending = new Map<string, Timestamp>();
/** The last day of a domain, or of a project's plan. */
const lastDay = (what: string) =>
  dayIn(customers.flatMap(owned).find((d) => d.name === what)?.days ?? 31);

const vat = { kind: SaleKind.HOME, country: "DE", name: "VAT", rate: 1900 };

const bill = (
  number: number,
  c: CustomerOfHouse,
  cents: number,
  issued: number,
  state: InvoiceState,
): MessageInitShape<typeof InvoiceSchema> => ({
  id: `i${number}`,
  kind: InvoiceKind.INVOICE,
  state,
  number: `N-${new Date(Date.now() - issued * day).getFullYear()}-${number}`,
  issuedOn: dayIn(-issued),
  dueOn: dayIn(14 - issued),
  ...withTax(cents),
  owed: euro(state === InvoiceState.SETTLED ? 0 : cents),
  customerId: c.id,
  customerName: c.name,
  reference: `RF18 N26${number}`,
  language: "en",
  sellerId: "nordlicht",
  sellerName: "Nordlicht Hosting GmbH",
  what: [`${planOf(c.plan).name} (${c.project})`],
  lines: 1,
});

const named = (id: string) => customers.find((c) => c.id === id) as CustomerOfHouse;

/** The bills of all: three of them late, and Anna's for the year. */
export const bills: MessageInitShape<typeof InvoiceSchema>[] = [
  bill(1207, anna, 1200, 17, InvoiceState.SETTLED),
  bill(1198, named("studio-kern"), 2400, 3, InvoiceState.OPEN),
  bill(1190, named("harbour-books"), 1200, 20, InvoiceState.OVERDUE),
  bill(1188, named("lab-forty"), 14_400, 19, InvoiceState.OVERDUE),
  bill(1181, named("radio-quer"), 3000, 16, InvoiceState.OVERDUE),
  ...Array.from({ length: 26 }, (_, i): MessageInitShape<typeof InvoiceSchema> => {
    const b = bill(1100 - i * 41, anna, 1200, 47 + i * 30, InvoiceState.SETTLED);
    // Once a year, her domain is on it, too.
    if (i % 12 === 8) {
      Object.assign(b, withTax(2690), {
        what: [`Medium (${anna.project})`, "The domain annas-tulips.example"],
        lines: 2,
      });
    }
    return b;
  }),
];

/** What others have: paid bills, one that is not sent yet, and one that takes something back. */
const others: MessageInitShape<typeof InvoiceSchema>[] = [
  {
    ...bill(1210, named("weingut-hall"), 11_900, 1, InvoiceState.DRAFT),
    number: "",
    issuedOn: undefined,
    dueOn: undefined,
    what: ["Moving the old shop"],
  },
  ...["olive-and-salt", "fahrschule-weber", "northside-yoga", "tischlerei-brandt"].map((id, i) =>
    bill(1179 - i, named(id), planOf(named(id).plan).month, 20 + i, InvoiceState.SETTLED),
  ),
  {
    ...bill(41, named("paper-moon"), 1200, 21, InvoiceState.SETTLED),
    kind: InvoiceKind.CREDIT_NOTE,
    number: "C-2026-0041",
    correctsId: "i1102",
    correctsNumber: "N-2026-1102",
  },
  ...["kita-sonnenhof", "praxis-dr-vogt", "cafe-lumen"].map((id, i) =>
    bill(1175 - i, named(id), planOf(named(id).plan).month, 24 + i, InvoiceState.SETTLED),
  ),
];
/** All of them, the newest first. What is not sent yet was written last. */
const everyone = [...bills, ...others].sort(
  (a, b) => Number(b.issuedOn?.seconds ?? 1e12) - Number(a.issuedOn?.seconds ?? 1e12),
);
const inState = (state: InvoiceState) => everyone.filter((b) => b.state === state);
/** The one that is late the longest comes first. */
const overdue = () => inState(InvoiceState.OVERDUE).reverse();

const owedBy = (customer: string) =>
  bills
    .filter((b) => b.customerId === customer)
    .reduce((sum, b) => sum + Number(b.owed?.units ?? 0n), 0);

/** Who got more time to pay, in days from today, and why. */
const moreTime = new Map([
  ["lab-forty", { days: 14, why: "They called, the money is on its way." }],
]);

/**
 * The late ones: one had its first letter, one has more time, and of one the card was refused twice. What comes
 * then is as far apart as the rules below have it.
 */
function late(): MessageInitShape<typeof LateBillSchema>[] {
  return overdue().map((b) => {
    const told = b.customerId === "harbour-books";
    const waits = moreTime.get(b.customerId ?? "");
    // After the time that they got, all begins anew.
    const first = waits ? waits.days + 3 : told ? -2 : 4;
    const ahead = [
      { step: LateStep.FIRST_LETTER, on: dayIn(first) },
      { step: LateStep.SECOND_LETTER, on: dayIn(first + 7) },
      { step: LateStep.LAST_LETTER, on: dayIn(first + 20) },
      { step: LateStep.SUSPENDED, on: dayIn(first + 21) },
      { step: LateStep.ENDS_LETTER, on: dayIn(first + 74) },
      { step: LateStep.ENDED, on: dayIn(first + 81) },
    ].slice(told && !waits ? 1 : 0);
    return {
      customerId: b.customerId,
      customerName: b.customerName,
      invoiceId: b.id,
      number: b.number,
      owed: b.owed,
      dueOn: b.dueOn,
      letters: told ? [{ letter: LateStep.FIRST_LETTER, sentOn: dayIn(-2) }] : [],
      next: waits ? undefined : ahead[0]?.step,
      nextOn: waits ? undefined : ahead[0]?.on,
      projects: [named(b.customerId ?? "").project],
      ahead,
      ...(waits && {
        wait: LateWait.MORE_TIME,
        moreUntil: dayIn(waits.days),
        moreWhy: waits.why,
      }),
      ...(!told && !waits && { tries: 2, refusal: "The card was declined.", tryOn: dayIn(3) }),
    };
  });
}

const orders: MessageInitShape<typeof OrderSchema>[] = [
  {
    id: "o1",
    number: "B-2026-311",
    state: OrderState.REVIEW,
    productName: "Medium",
    name: "Theo Marsh",
    gross: euro(12_000),
    createdAt: ago(2 * hour),
    reviewSince: ago(2 * hour),
    reviewUntil: ago(-7 * day),
    email: "theo@marsh-gardens.example",
    domain: "marsh-gardens.example",
    address: "Marsh Lane 4, Bristol",
    signs: [
      "The third order from the same place in an hour.",
      "The card is from another country than the address.",
    ],
    knownBy: [UnwelcomeKind.EMAIL, UnwelcomeKind.CARD, UnwelcomeKind.NETWORK],
  },
  {
    id: "o2",
    number: "B-2026-310",
    state: OrderState.ACCEPTED,
    productName: "Small",
    name: "Nora Lind",
    customerId: "atelier-nova",
    gross: euro(600),
    createdAt: ago(5 * hour),
    acceptedAt: ago(5 * hour),
    email: "nora@atelier-nova.example",
    domain: "atelier-nova.example",
  },
  {
    id: "o3",
    number: "B-2026-309",
    state: OrderState.ACCEPTED,
    productName: "Medium",
    name: "Bikes of Westend",
    customerId: "bikes-of-westend",
    gross: euro(9600),
    voucher: "HELLO20",
    createdAt: ago(2 * day),
    acceptedAt: ago(2 * day),
  },
  {
    id: "o4",
    number: "B-2026-307",
    state: OrderState.WAITING,
    productName: "Small",
    name: "Kita Sonnenhof",
    customerId: "kita-sonnenhof",
    gross: euro(600),
    transfer: true,
    createdAt: ago(5 * day),
  },
  {
    id: "o5",
    number: "B-2026-305",
    state: OrderState.REFUSED,
    productName: "Large",
    name: "",
    gross: euro(24_000),
    createdAt: ago(8 * day),
    moneyBack: OrderMoney.DONE,
  },
];

/** Besides the plans: an extra, work that people do, and something that nobody can get any more. */
const besides: MessageInitShape<typeof ProductSchema>[] = [
  {
    id: "product-room",
    kind: ProductKind.EXTRA,
    name: "20 GB more",
    description: "More disk space for a project.",
    shelf: Shelf.ON_SALE,
    extras: [{ kind: LimitKind.DISK_SPACE, most: 20n * 1024n ** 3n }],
    prices: [
      { id: "m-room", period: Period.MONTH, amount: euro(300), taxIncluded: true },
      { id: "y-room", period: Period.YEAR, amount: euro(3000), taxIncluded: true },
    ],
    subscriptions: 31,
    language: "en",
  },
  {
    id: "product-care",
    kind: ProductKind.OTHER,
    byHand: true,
    name: "Looking after a shop",
    description: "Updates, backups and a hand when something breaks.",
    shelf: Shelf.ON_REQUEST,
    prices: [{ id: "m-care", period: Period.MONTH, amount: euro(17_900), taxIncluded: true }],
    subscriptions: 29,
    language: "en",
  },
  {
    id: "product-move",
    kind: ProductKind.OTHER,
    byHand: true,
    name: "Moving your site",
    description: "We bring your site here by hand.",
    shelf: Shelf.ON_REQUEST,
    prices: [{ id: "o-move", period: Period.ONCE, amount: euro(4900), taxIncluded: true }],
    language: "en",
  },
  {
    id: "product-2024",
    kind: ProductKind.HOSTING,
    name: "Medium 2024",
    shelf: Shelf.RETIRED,
    planId: "medium",
    planName: "Medium",
    prices: [{ id: "m-2024", period: Period.MONTH, amount: euro(900), taxIncluded: true }],
    subscriptions: 12,
    language: "en",
  },
];

const needs = [
  ...[
    NeedKind.SELLER,
    NeedKind.TAXES,
    NeedKind.PRODUCT,
    NeedKind.PAYMENT,
    NeedKind.EMAIL,
    NeedKind.ADDRESS,
    NeedKind.SERVER,
    NeedKind.TERMS,
    NeedKind.PRIVACY,
  ].map((kind) => ({ kind, met: true })),
  { kind: NeedKind.BACKUPS, met: true, advice: true },
  {
    kind: NeedKind.LANGUAGES,
    met: false,
    advice: true,
    missing: "20 GB more has no words in German.",
  },
  {
    kind: NeedKind.SITE_ADDRESSES,
    met: false,
    advice: true,
    missing: "New sites are at sslip.io until they have a domain.",
  },
];

/** How many have each product, what that is a month without tax, and how many end soon. */
const brings: Record<string, [times: number, cents: number, ending: number]> = {
  care: [29, 436_218, 0],
  medium: [86, 86_723, 2],
  small: [104, 52_437, 1],
  large: [18, 36_303, 0],
  room: [31, 7815, 0],
  "2024": [12, 9076, 1],
};

const months = [3920, 4110, 4260, 4390, 4720, 4980, 5030, 5290, 5610, 5870, 6270, 6480];

/** The card with which Anna pays. It ends with this month. */
const card = () => {
  const now = new Date();
  return {
    kind: "card",
    brand: "Visa",
    last4: "4242",
    endsMonth: now.getUTCMonth() + 1,
    endsYear: now.getUTCFullYear(),
    agreedAt: ago(1000 * day),
    agreedText: "Nordlicht Hosting may take what I owe from this card.",
  };
};

export function money(): Made[] {
  return [
    made(InvoiceService, {
      listInvoices: (r) => ({ invoices: bills.filter((b) => b.customerId === r.customerId) }),
      listAllInvoices: (r) => {
        const words = r.search.toLowerCase();
        const found = (r.state ? inState(r.state) : everyone).filter((b) =>
          `${b.number} ${b.customerName}`.toLowerCase().includes(words),
        );
        return { invoices: found.slice(0, 20), more: found.length > 20 };
      },
      countInvoices: () => ({
        all: 2611,
        drafts: inState(InvoiceState.DRAFT).length,
        open: inState(InvoiceState.OPEN).length,
        overdue: inState(InvoiceState.OVERDUE).length,
        owed: [{ owed: euro(21_000), overdue: euro(18_600) }],
      }),
      readInvoice: (r) => {
        const invoice = everyone.find((b) => b.id === r.invoiceId && b.customerId === r.customerId);
        if (!invoice) return {};
        const gross = Number(invoice.gross?.units ?? 0n);
        const owes = invoice.state !== InvoiceState.SETTLED;
        const first = invoice.what?.[0] ?? "";
        const domain = invoice.what?.[1];
        // What is on it adds up to it.
        const parts = domain ? [gross - 1490, 1490] : [gross];
        return {
          details: {
            invoice,
            lines: parts.map((cents, n) => ({
              description: n === 0 ? first : domain,
              quantity: 1,
              price: euro(cents),
              taxIncluded: true,
              net: withTax(cents).net,
              tax: 1,
            })),
            taxes: [{ tax: vat, net: invoice.net, amount: invoice.tax }],
            parties: {
              seller: {
                name: "Nordlicht Hosting GmbH",
                address: {
                  lines: ["Hafenstraße 9"],
                  postcode: "24103",
                  city: "Kiel",
                  country: "DE",
                },
                bank: {
                  holder: "Nordlicht Hosting GmbH",
                  number: "DE89370400440532013000",
                },
              },
              buyer: {
                name: invoice.customerName,
                address: {
                  lines: ["Gartenweg 12"],
                  postcode: "60318",
                  city: "Frankfurt",
                  country: "DE",
                },
              },
            },
            ...(invoice.number && {
              emails: [
                {
                  address: named(r.customerId).email,
                  askedAt: invoice.issuedOn,
                  sentAt: invoice.issuedOn,
                },
              ],
            }),
            ...(owes && { payUrl: `https://panel.nordlicht.example/pay/${invoice.id}` }),
          },
        };
      },
    }),
    made(OldBillsService, { listOldBills: () => ({}) }),
    made(AheadService, {
      readAhead: (r) => {
        const c = named(r.customerId);
        const plan = planOf(c.plan);
        return {
          bills: [
            {
              billOn: dayIn(2),
              dueOn: dayIn(15),
              lines: [
                { description: `${plan.name} (${c.project})`, from: dayIn(15), to: dayIn(45) },
              ],
              gross: euro(plan.month),
              taken: true,
            },
            ...owned(c).map(({ name, days, cents }) => ({
              billOn: dayIn(days - 14),
              dueOn: dayIn(days),
              lines: [
                { description: `The domain ${name}`, from: dayIn(days), to: dayIn(days + 365) },
              ],
              gross: euro(cents),
              taken: true,
            })),
          ],
          late: bills
            .filter((b) => b.customerId === c.id && b.state === InvoiceState.OVERDUE)
            .map((b) => ({
              invoiceId: b.id,
              number: b.number,
              owed: b.owed,
              dueOn: b.dueOn,
              refused: true,
              tryOn: dayIn(5),
              projects: [c.project],
              stopsOn: dayIn(12),
              endsOn: dayIn(57),
            })),
        };
      },
    }),
    made(PaymentService, {
      readAccount: (r) => ({
        balances: [
          {
            owed: euro(owedBy(r.customerId)),
            overdue: euro(owedBy(r.customerId)),
            credit: euro(0),
          },
        ],
        movements: bills
          .filter((b) => b.customerId === r.customerId && b.state === InvoiceState.SETTLED)
          .map((b) => ({
            id: `p-${b.id}`,
            kind: MovementKind.RECEIVED,
            at: b.dueOn,
            amount: b.gross && { ...b.gross, units: -(b.gross.units ?? 0n) },
            invoiceId: b.id,
            invoiceNumber: b.number,
            method: PaymentMethod.ONLINE,
          })),
      }),
    }),
    made(WayService, {
      readWay: () => ({ way: card(), offered: true, automatic: true }),
      addWay: () => ({ url: "https://pay.stripe.example/c/made-up", expiresAt: ago(-hour) }),
    }),
    made(BillingSettingsService, {
      readBillingSettings: () => ({
        today: dayIn(0),
        settings: {
          invoices: { prefix: "N-{year}-", digits: 4, next: 1211n, example: "N-2026-1211" },
          creditNotes: { prefix: "C-{year}-", digits: 4, next: 42n, example: "C-2026-0042" },
          dueDays: 14,
          language: "en",
          footer: "Thank you for being with us.",
        },
      }),
    }),
    made(BuyerService, {
      readBuyer: (r) => {
        const c = named(r.customerId);
        return {
          buyer: {
            firm: true,
            name: c.name,
            address: {
              lines: ["Gartenweg 12"],
              postcode: "60318",
              city: "Frankfurt",
              country: "DE",
            },
            email: c.email,
            language: "en",
            updatedAt: ago(300 * day),
          },
          tax: vat,
        };
      },
    }),
    made(SubscriptionService, {
      listSubscriptions: (r) => {
        const c = customers.find((x) => x.id === r.customerId);
        if (!c) return {};
        const plan = planOf(c.plan);
        return {
          subscriptions: [
            {
              id: `s-${c.id}`,
              productName: plan.name,
              productDescription: plan.description,
              kind: ProductKind.HOSTING,
              planName: plan.name,
              price: { id: `m-${plan.id}`, period: Period.MONTH, amount: euro(plan.month) },
              agreedAt: ago(c.days * day),
              projectId: c.project,
              projectName: c.project,
              startedAt: ago(c.days * day),
              tax: vat,
              pays: withTax(plan.month),
              billedTo: dayIn(15),
              renews: true,
              endsOn: ending.get(`s-${c.id}`),
            },
            // A year of each domain.
            ...owned(c).map(({ name, days, cents }) => ({
              id: `s-${name}`,
              productName: name,
              productDescription: "A domain, for a year.",
              kind: ProductKind.DOMAIN,
              price: { id: "y-example", period: Period.YEAR, amount: euro(cents) },
              agreedAt: ago((365 - days) * day),
              startedAt: ago((365 - days) * day),
              tax: vat,
              pays: withTax(cents),
              billedTo: dayIn(days),
              renews: true,
              endsOn: ending.get(`s-${name}`),
            })),
          ],
        };
      },
    }),
    made(EndingService, {
      readEnding: (r) => {
        const what = r.subscriptionId.slice(2);
        const isDomain = what.includes(".");
        return {
          rule: isDomain ? EndingRule.PERIOD : EndingRule.NOTICE,
          endsOn: lastDay(what),
          ...(isDomain ? { domainName: what, domainUntil: lastDay(what) } : { projectName: what }),
        };
      },
      planEnding: (r) => {
        const endsOn = lastDay(r.subscriptionId.slice(2));
        ending.set(r.subscriptionId, endsOn);
        return { endsOn, confirmed: true };
      },
      takeBackEnding: (r) => {
        ending.delete(r.subscriptionId);
        return {};
      },
      sayWhyItEnds: () => ({}),
      listEndings: () => ({
        leaveEarly: true,
        allBack: true,
        endings: [
          {
            subscriptionId: "s-paper-moon",
            customerId: "paper-moon",
            customerName: "Paper Moon",
            description: "Small (paper-moon)",
            endsOn: dayIn(24),
            saidAt: ago(6 * day),
            saidBy: named("paper-moon").owner,
            byCustomer: true,
          },
        ],
      }),
      listEnded: () => ({ remove: true, removeDays: 30 }),
    }),
    made(ChangeService, {
      listChoices: (r) => {
        const c = customers.find((x) => x.id === r.customerId);
        const has = planOf(c?.plan ?? "");
        return {
          choices: plans
            .filter((p) => p.month > has.month)
            .map((p) => ({
              productName: p.name,
              productDescription: p.description,
              price: { id: `m-${p.id}`, period: Period.MONTH, amount: euro(p.month) },
              pays: withTax(p.month).gross,
              from: dayIn(0),
              atOnce: true,
              bill: withTax(Math.round((p.month * 11) / 31)).gross,
              comesBack: withTax(Math.round((has.month * 11) / 31)).gross,
              limits: limitsOf(p),
            })),
        };
      },
      changeSubscription: (r) => {
        const c = customers.find((x) => x.id === r.customerId);
        if (c) c.plan = r.priceId.slice(2);
        return { from: dayIn(0) };
      },
    }),
    made(RenewalService, {
      readRenewals: () => ({
        automatic: true,
        leadDays: 14,
        remindDays: 31,
        remindShort: true,
        coming: customers.slice(0, 8).map((c, i) => ({
          customerId: c.id,
          customerName: c.name,
          billOn: dayIn(3 + i * 2),
          lines: [{ subscriptionId: `s-${c.id}`, description: planOf(c.plan).name }],
          gross: euro(planOf(c.plan).month),
        })),
      }),
    }),
    made(ProductService, {
      listProducts: () => ({
        language: "en",
        products: [
          ...plans.map((p) => ({
            id: `product-${p.id}`,
            kind: ProductKind.HOSTING,
            name: p.name,
            description: p.description,
            shelf: Shelf.ON_SALE,
            planId: p.id,
            planName: p.name,
            prices: [
              {
                id: `m-${p.id}`,
                period: Period.MONTH,
                amount: euro(p.month),
                taxIncluded: true,
                subscriptions: brings[p.id]?.[0],
              },
              {
                id: `y-${p.id}`,
                period: Period.YEAR,
                amount: euro(p.month * 10),
                taxIncluded: true,
                subscriptions: 4,
              },
            ],
            createdAt: ago(1300 * day),
            updatedAt: ago(200 * day),
            subscriptions: brings[p.id]?.[0],
            language: "en",
            words: [{ language: "de", name: p.name, description: "Für eine Website." }],
          })),
          ...besides,
        ],
      }),
      listPrices: () => ({
        prices: [
          {
            id: "m-old",
            period: Period.MONTH,
            amount: euro(1000),
            taxIncluded: true,
            createdAt: ago(1300 * day),
            endedAt: ago(400 * day),
            subscriptions: 9,
          },
        ],
      }),
      updateProduct: () => ({}),
      setPrices: () => ({}),
    }),
    made(SellerService, {
      listSellers: () => ({
        sellers: [
          {
            id: "nordlicht",
            name: "Nordlicht Hosting GmbH",
            first: true,
            brands: [
              { id: "nordlicht", name: "Nordlicht Hosting", url: "https://my.nordlicht.example" },
            ],
          },
        ],
      }),
      readSeller: () => ({
        seller: {
          id: "nordlicht",
          legalName: "Nordlicht Hosting GmbH",
          tradeName: "Nordlicht Hosting",
          address: {
            lines: ["Hafenstraße 4"],
            postcode: "60327",
            city: "Frankfurt",
            country: "DE",
          },
          email: "hello@nordlicht.example",
          currency: "EUR",
          taxNumber: "DE129273398",
          bank: { number: "DE02 1203 0000 0000 2020 51", bankName: "A bank in Frankfurt" },
          updatedAt: ago(400 * day),
        },
      }),
      listCurrencies: () => ({
        currencies: [
          { code: "EUR", name: "Euro", decimals: 2 },
          { code: "GBP", name: "Pound sterling", decimals: 2 },
          { code: "USD", name: "US dollar", decimals: 2 },
        ],
      }),
    }),
    made(VoucherService, {
      listVouchers: () => ({
        vouchers: [
          {
            id: "v1",
            code: "HELLO20",
            kind: VoucherKind.PERCENT,
            percent: 2000,
            periods: 1,
            newOnly: true,
            uses: 14,
          },
          {
            id: "v2",
            code: "TULIPS",
            kind: VoucherKind.AMOUNT,
            amount: euro(500),
            periods: 3,
            uses: 1,
            mostUses: 10,
            note: "For the market in May",
          },
          {
            id: "v3",
            code: "SUMMER",
            kind: VoucherKind.NO_FEE,
            uses: 3,
            stoppedAt: ago(90 * day),
          },
        ],
      }),
    }),
    made(OrderService, {
      readShop: () => ({
        needs,
        ready: true,
        settings: { open: true, waitForDebits: true, looks: ShopLooks.SIGNS },
        url: "https://my.nordlicht.example/store",
        lookedAt: 9,
        lookedAtAccepted: 7,
      }),
      listOrders: () => ({ orders }),
      acceptOrder: (r) => {
        const o = orders.find((x) => x.id === r.id);
        if (o) Object.assign(o, { state: OrderState.ACCEPTED, acceptedAt: ago(0) });
        return {};
      },
      listUnwelcome: () => ({
        unwelcome: [
          {
            id: "u1",
            kind: UnwelcomeKind.DOMAIN,
            value: "mail-for-a-day.example",
            reason: "Five orders in a night",
            endsAt: ago(-200 * day),
            createdBy: "Jonas Falk",
          },
        ],
      }),
    }),
    made(LateService, {
      giveMoreTime: (r) => {
        const until = r.until && timestampDate(r.until).getTime();
        const days = until ? Math.round((until - timestampMs(dayIn(0))) / day) : 0;
        if (until) moreTime.set(r.customerId, { days, why: r.why });
        else moreTime.delete(r.customerId);
        return {};
      },
      listLate: (r) => ({
        rules: {
          on: true,
          firstLetterDays: 3,
          since: ago(400 * day),
          suspendDays: 21,
          endDays: 60,
          least: [euro(500)],
        },
        bills: late().filter((b) => r.customerId === "" || b.customerId === r.customerId),
        leftOut: [
          {
            customerId: "praxis-dr-vogt",
            customerName: "Praxis Dr. Vogt",
            why: "They pay once a year by hand.",
            at: ago(300 * day),
          },
        ].filter((l) => r.customerId === "" || l.customerId === r.customerId),
        emails: true,
        transfers: true,
        transfersTo: dayIn(-1),
      }),
    }),
    made(AgainService, {
      listGoods: () => ({
        shop: {
          host: "Nordlicht Hosting",
          open: true,
          language: "en",
          country: "DE",
          goods: [
            {
              productId: "product-room",
              kind: ProductKind.EXTRA,
              name: "10 GB more",
              description: "More disk space for a project.",
              offers: [{ priceId: "m-room", period: Period.MONTH, each: euro(200) }],
            },
            {
              productId: "product-small",
              kind: ProductKind.HOSTING,
              name: "A second place",
              description: "For another project, with the plan Small.",
              offers: [
                { priceId: "m-small", period: Period.MONTH, each: euro(600) },
                { priceId: "y-small", period: Period.YEAR, each: euro(6000) },
              ],
              site: true,
              wordPress: true,
            },
          ],
        },
        domains: true,
        leadsHere: true,
        holder: {
          firstName: "Anna",
          lastName: "Berg",
          street: "Tulpenweg 5",
          postcode: "10115",
          city: "Berlin",
          country: "DE",
          email: "anna@annas-tulips.example",
        },
      }),
      findDomains: (r) => {
        const [label = "", ending] = r.text.toLowerCase().split(/\.(.*)/);
        const first = endings.filter(([e]) => e === ending);
        return {
          found: {
            label,
            otherEnding: ending && first.length === 0 ? ending : "",
            domains: [...first, ...endings.filter((e) => !first.includes(e))].map(([e, cents]) => {
              const name = `${label}.${e}`;
              const has = taken.includes(name);
              return {
                name,
                free: has ? DomainFree.NO : DomainFree.YES,
                priceId: `price-${e}`,
                each: euro(cents),
                canMove: has,
              };
            }),
          },
        };
      },
      lookAtMove: (r) => ({
        domain: {
          domain: {
            name: r.name,
            free: DomainFree.NO,
            priceId: "price-example",
            each: euro(1490),
            canMove: true,
          },
          nameServers: ["ns1.other-host.example", "ns2.other-host.example"],
        },
      }),
      quoteAgain: (r) => {
        const each = endings.find(([e]) => r.wish?.name.endsWith(`.${e}`))?.[1] ?? 1490;
        return {
          quote: {
            button: "Order with obligation to pay",
            facts: [`The domain ${r.wish?.name}`, "It renews each year, until you end it."],
            consents: [
              { kind: ConsentKind.DOMAIN, text: "I agree to the terms of the registrar." },
            ],
            gross: euro(each),
            tax: euro(each - Math.round(each / 1.19)),
          },
        };
      },
    }),
    made(NumbersService, {
      readNumbers: () => ({
        currencies: [
          {
            currency: "EUR",
            monthly: euro(648_000),
            customers: 214,
            ending: euro(4200),
            unpaid: euro(18_600),
            months: months.map((m, i) => ({
              month: monthBack(11 - i),
              monthly: euro(m * 100),
              customers: 131 + i * 7,
              change: {
                fromNew: euro(24_000),
                fromBack: euro(0),
                fromMore: euro(6000),
                fromLess: euro(-2400),
                fromLeft: euro(-6600),
                customersNew: 9 + (i % 4),
                customersBack: 0,
                customersLeft: 2 + (i % 2),
                customersBefore: 124 + i * 7,
              },
              billed: euro(m * 100),
              credited: euro(1200),
              received: euro(m * 98),
              returned: euro(600),
              fees: euro(m * 2),
            })),
            lost: [{ way: LeavingWay.CANCELLED, customers: 2, monthly: euro(1800) }],
            products: Object.entries(brings)
              .sort(([, a], [, b]) => b[1] - a[1])
              .map(([id, [times, cents, ending]]) => ({
                productId: `product-${id}`,
                name:
                  plans.find((p) => p.id === id)?.name ??
                  besides.find((p) => p.id === `product-${id}`)?.name,
                times,
                monthly: euro(cents),
                ending,
              })),
            owed: [{ lateFrom: 1, bills: 3, customers: 3, owed: euro(18_600) }],
            toCome: months.map((_, i) => ({
              month: monthBack(-i),
              net: euro(i === 2 ? 1_124_000 : 590_000 + i * 2000),
            })),
          },
        ],
        knownSince: ago(800 * day),
      }),
    }),
  ];
}
