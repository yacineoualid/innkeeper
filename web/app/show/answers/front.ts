// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError } from "@connectrpc/connect";
import {
  AuthService,
  CancellationService,
  ConsentKind,
  DomainFree,
  InvitationKind,
  InvitationService,
  OrderAccount,
  OrderState,
  PayService,
  PayState,
  Period,
  ProductKind,
  RecoveryService,
  ReportPageService,
  SetupService,
  ShopService,
  SiteBegins,
  SiteStep,
  TermsRole,
  WithdrawalService,
} from "@innkeeper/api";
import {
  ago,
  dayIn,
  euro,
  limitsOf,
  minute,
  type PlanOfHouse,
  planOf,
  plans,
  withTax,
} from "../house.ts";
import { type Made, made } from "../transport.ts";
import { visitor } from "../visitor.ts";

/** The host, as strangers know them. */
export const host = "Nordlicht Hosting";

export const foot = (language: string) => {
  const de = language === "de";
  return {
    host,
    language: de ? "de" : "en",
    texts: [
      { role: TermsRole.PROVIDER, name: de ? "Impressum" : "Who we are", versionId: "provider" },
      { role: TermsRole.PRIVACY, name: de ? "Datenschutz" : "Privacy", versionId: "privacy" },
      { role: TermsRole.TERMS, name: de ? "AGB" : "Terms", versionId: "terms" },
    ],
    cancel: true,
    withdraw: true,
    report: true,
    helpEmail: "hello@nordlicht.example",
    shop: true,
    domains: true,
    helpPages: true,
    statusUrl: "https://status.nordlicht.example/",
  };
};

const fee = (p: PlanOfHouse) => (p.id === "large" ? 1500 : 0);
const year = (p: PlanOfHouse) => p.month * 10;

const offersOf = (p: PlanOfHouse) => [
  {
    priceId: `${p.id}-month`,
    period: Period.MONTH,
    each: euro(p.month),
    taxed: true,
    ...(fee(p) ? { fee: euro(fee(p)) } : {}),
  },
  {
    priceId: `${p.id}-year`,
    period: Period.YEAR,
    each: euro(year(p)),
    byTheMonth: euro(Math.round(year(p) / 12)),
    taxed: true,
  },
];

const domain = 890;
/** Names that somebody has already. */
const taken = ["tulips", "annas-tulips.com"];

const quote = (priceId: string, voucher: string, name: string) => {
  const [id = "", often] = priceId.split("-");
  const plan = planOf(id);
  const yearly = often === "year";
  const each = yearly ? year(plan) : plan.month;
  const begins = yearly ? 0 : fee(plan);
  const half = voucher.toUpperCase() === "WELCOME";
  const first = half ? Math.round(each / 2) : each;
  const sum = withTax(first + begins + (name ? domain : 0));
  const price = (cents: number) => `€${(cents / 100).toFixed(2)}`;
  return {
    ...sum,
    productName: plan.name,
    lines: [
      { description: `${plan.name}, one ${yearly ? "year" : "month"}`, price: euro(first) },
      ...(begins ? [{ description: "To begin with, once", price: euro(begins) }] : []),
      ...(name ? [{ description: `${name}, one year`, price: euro(domain) }] : []),
    ],
    facts: [
      plan.name,
      `${plan.sites} website${plan.sites === 1 ? "" : "s"}, ${plan.gb} GB, ${plan.mailboxes} mailboxes`,
      `${price(each)} a ${yearly ? "year" : "month"}, 19% VAT is in it`,
      `It goes on ${yearly ? "year by year" : "month by month"}. You can end it at the end of each ${yearly ? "year" : "month"}`,
      ...(name ? [name, `${price(domain)} a year, 19% VAT is in it. It goes on year by year`] : []),
      `To pay now: ${price(Number(sum.gross.units))}`,
    ],
    domainName: name,
    consents: [
      { kind: ConsentKind.TERMS, text: "I have read the terms, and agree to them." },
      {
        kind: ConsentKind.BEGIN,
        text: "Please begin at once, before the time in which I can withdraw is over.",
      },
    ],
    button: "Order with obligation to pay",
    voucher: half ? "WELCOME" : "",
    voucherProblem: voucher && !half ? "there is no such voucher" : "",
    checkout: {
      service: "stripe",
      // The fields are drawn by the page of the show house: nothing is loaded from Stripe.
      script: "data:text/javascript,",
      key: "pk_test_show",
      amount: sum.gross.units,
      currency: "eur",
    },
    transfer: true,
    texts: foot("en").texts.slice(1),
  };
};

const ordered = {
  number: "B7K2-9QXM",
  host,
  state: OrderState.ACCEPTED,
  productName: "Medium",
  gross: euro(2090),
  hostEmail: "hello@nordlicht.example",
};
const site = {
  projectId: "annas-tulips",
  address: "https://annas-tulips.example",
  domain: "annas-tulips.example",
  begins: SiteBegins.WORD_PRESS,
};

/** Orders, by what stands in their addresses. */
const orders: Record<string, object> = {
  making: { ...ordered, site: { ...site, step: SiteStep.APP }, account: OrderAccount.OFFERED },
  there: { ...ordered, site: { ...site, step: SiteStep.READY }, account: OrderAccount.THERE },
  transfer: {
    ...ordered,
    state: OrderState.WAITING,
    bank: {
      holder: "Nordlicht Hosting GmbH",
      number: "DE12500105170648489890",
      bankCode: "INGDDEFFXXX",
      bankName: "ING",
    },
    reference: "RF18R1190",
    payBy: dayIn(14),
  },
};

/** Invitations, by what stands behind the # of their links. */
const invitations: Record<string, object> = {
  project: {
    kind: InvitationKind.PROJECT,
    organizationName: "Annas Tulips",
    projectName: "annas-tulips",
    roleName: "Member",
    inviterName: "Anna Berger",
    permissions: ["hosting.read", "hosting.manage", "backups.take"],
  },
  staff: {
    kind: InvitationKind.STAFF,
    organizationName: host,
    roleName: "Support",
    inviterName: "Jonas Falk",
    permissions: ["support.read", "support.answer", "customers.read", "hosting.read"],
  },
  ordered: {
    kind: InvitationKind.CUSTOMER,
    organizationName: "Mara Lindqvist",
    roleName: "Owner",
    order: { number: "B7K2-9QXM", language: "en", host, name: "Mara Lindqvist" },
  },
};

/** What holds for Mara alone: she is not signed in, and has no account. */
const mara = (): Made[] =>
  visitor() !== "mara"
    ? []
    : [
        made(AuthService, {
          getCurrentUser: () => {
            throw new ConnectError("sign in to continue", Code.Unauthenticated);
          },
        }),
      ];

/** What strangers ask: what is for sale, an order, a bill by its link, and the way in. */
export const front = (): Made[] => [
  ...mara(),
  made(InvitationService, {
    getInvitation: ({ token }) => ({
      email: "mara@lindqvist.example",
      expiresAt: dayIn(6),
      ...(invitations[token] ?? invitations.project),
    }),
  }),
  made(SetupService, { getSetupState: () => ({ needsFirstAdmin: false }) }),
  made(RecoveryService, {
    getRecoveryOptions: () => ({ emails: true }),
    requestRecovery: () => ({}),
    getRecovery: () => ({
      name: "Anna Berger",
      email: "anna@annas-tulips.example",
      expiresAt: ago(-25 * minute),
    }),
  }),
  made(CancellationService, {
    readCancellationPage: () => ({ offered: true, host, language: "en" }),
  }),
  made(WithdrawalService, {
    readWithdrawalPage: () => ({ offered: true, host, language: "en" }),
  }),
  made(ReportPageService, {
    readReportPage: () => ({
      offered: true,
      host,
      language: "en",
      contacts: {
        customersEmail: "hello@nordlicht.example",
        authoritiesEmail: "law@nordlicht.example",
        authoritiesLanguages: ["de", "en"],
      },
    }),
  }),
  made(ShopService, {
    readShopfront: ({ language }) => ({
      host,
      open: true,
      country: "DE",
      language: language === "de" ? "de" : "en",
      foot: foot(language),
      domains: true,
      domainFrom: euro(domain),
      nightlyCopies: true,
      goods: plans.map((p) => ({
        productId: p.id,
        kind: ProductKind.HOSTING,
        name: p.name,
        description: p.description,
        limits: limitsOf(p),
        offers: offersOf(p),
        site: true,
        wordPress: true,
        bring: true,
      })),
    }),
    readFoot: ({ language }) => ({ foot: foot(language) }),
    readShopText: ({ language }) => ({
      name: "Terms",
      body: "## What we do\n\nWe keep your website on our servers, and your mail.\n\n## What you do\n\nYou pay by the day that stands on the bill.",
      language: language === "de" ? "de" : "en",
      number: 1,
      holdsFrom: dayIn(-200),
    }),
    quote: (r) => quote(r.priceId, r.voucher, r.wish?.name ?? ""),
    findNames: ({ text }) => {
      const label = text.toLowerCase().replace(/\..*$/, "");
      return {
        found: {
          label,
          domains: ["example", "com", "net", "de"].map((ending) => {
            const name = `${label}.${ending}`;
            const free = !taken.includes(label) && !taken.includes(name);
            return {
              name,
              free: free ? DomainFree.YES : DomainFree.NO,
              each: euro(domain + ending.length * 100 - 100),
            };
          }),
        },
      };
    },
    listDomainPrices: () => ({
      prices: [
        {
          ending: "de",
          each: euro(890),
          registrar: "Hafenregister",
          agreementUrl: "https://hafenregister.example/",
        },
        {
          ending: "com",
          each: euro(1490),
          back: euro(9900),
          registrar: "Hafenregister",
          agreementUrl: "https://hafenregister.example/",
        },
      ],
      rightsUrl: "https://www.icann.org/",
    }),
    placeOrder: () => ({ token: "making", forBrowser: "a secret" }),
    finishOrder: ({ token }) => ({ order: orders[token] ?? orders.making }),
    openAccount: () => ({ url: "/invite#token=ordered" }),
  }),
  made(PayService, {
    readPayPage: ({ token }) => ({
      state: token === "paid" ? PayState.SETTLED : PayState.OPEN,
      host,
      number: "R-1190",
      owed: euro(2180),
      language: "en",
      keepText: `${host} may take the next bills from it. You hear of each one a week before, and can end it in your panel.`,
      checkout: {
        service: "stripe",
        script: "data:text/javascript,",
        key: "pk_test_show",
        amount: 2180n,
        currency: "eur",
      },
      foot: foot("en"),
    }),
  }),
];
