// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Sample catalogue, prices and tax rules for the checkout prototype
 * (ADR-0016). This is not the tax engine: rates are sample values and VAT
 * numbers are checked for their format only. Amounts are in euro cents.
 */

export type Period = "month" | "year";
export type PlanId = "starter" | "pro" | "business";
export type AddOnId = "backups" | "priority" | "ip";

export interface Plan {
  id: PlanId;
  name: string;
  /** Price of one month; a year costs ten months. */
  monthlyCents: number;
  features: string;
  popular?: boolean;
  /** Add-ons the plan already includes. */
  includes?: AddOnId[];
}

export const plans: Plan[] = [
  { id: "starter", name: "Starter", monthlyCents: 400, features: "1 site, 10 GB, 5 mailboxes" },
  {
    id: "pro",
    name: "Pro",
    monthlyCents: 900,
    features: "10 sites, 50 GB, 50 mailboxes",
    popular: true,
  },
  {
    id: "business",
    name: "Business",
    monthlyCents: 1900,
    features: "Unlimited sites, 200 GB, priority support",
    includes: ["priority"],
  },
];

export interface AddOn {
  id: AddOnId;
  name: string;
  hint: string;
  monthlyCents: number;
}

export const addOns: AddOn[] = [
  { id: "backups", name: "Off-site backups", hint: "Daily, kept 90 days", monthlyCents: 300 },
  { id: "priority", name: "Priority support", hint: "Answers within an hour", monthlyCents: 500 },
  { id: "ip", name: "Dedicated IPv4 address", hint: "For one of your sites", monthlyCents: 400 },
];

/** Months charged for a period: a year is ten months, so two are free. */
export function monthsCharged(period: Period): number {
  return period === "year" ? 10 : 1;
}

export function planPrice(plan: Plan, period: Period): number {
  return plan.monthlyCents * monthsCharged(period);
}

export function findPlan(id: PlanId): Plan {
  const plan = plans.find((p) => p.id === id);
  if (!plan) throw new Error(`unknown plan ${id}`);
  return plan;
}

// --- Domains ---------------------------------------------------------------

/** Yearly prices of the extensions on sale. */
export const tlds: { tld: string; yearlyCents: number }[] = [
  { tld: "com", yearlyCents: 1299 },
  { tld: "eu", yearlyCents: 799 },
  { tld: "dev", yearlyCents: 1499 },
  { tld: "net", yearlyCents: 1399 },
];

export interface DomainResult {
  name: string;
  yearlyCents: number;
  available: boolean;
}

/** Names that are always taken, so the prototype shows that case. */
const taken = new Set(["example", "google", "hosting", "innkeeper", "mail", "shop", "test"]);

const labelPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

/**
 * The name part and, if given, the extension of what someone typed, such as
 * "https://www.Bakery.eu/" → { label: "bakery", tld: "eu" }. Null if it
 * cannot be a domain name.
 */
export function parseDomainQuery(query: string): { label: string; tld?: string } | null {
  const host = query
    .trim()
    .toLowerCase()
    .replace(/^[a-z]+:\/\//, "")
    .replace(/^www\./, "")
    .replace(/[/?#].*$/, "")
    .replace(/\.$/, "");
  const dot = host.indexOf(".");
  const label = dot < 0 ? host : host.slice(0, dot);
  const tld = dot < 0 ? undefined : host.slice(dot + 1);
  if (!labelPattern.test(label)) return null;
  if (tld !== undefined && !/^[a-z]{2,24}$/.test(tld)) return null;
  return tld ? { label, tld } : { label };
}

/** FNV-1a, so the same name always gives the same sample answer. */
function hash(text: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h;
}

/**
 * Sample availability for each extension on sale, the typed one first. A
 * third of names, and a few well-known ones, are taken.
 */
export function searchDomains(query: string): DomainResult[] | null {
  const parsed = parseDomainQuery(query);
  if (!parsed) return null;
  const order = [...tlds].sort(
    (a, b) => Number(b.tld === parsed.tld) - Number(a.tld === parsed.tld),
  );
  return order.map(({ tld, yearlyCents }) => {
    const name = `${parsed.label}.${tld}`;
    return { name, yearlyCents, available: !taken.has(parsed.label) && hash(name) % 3 !== 0 };
  });
}

/** Free names close to a label, for when the one searched for is taken. */
export function suggestDomains(label: string, count = 3): DomainResult[] {
  const variants = [`${label}hq`, `get${label}`, `${label}online`, `my${label}`];
  return variants
    .flatMap((v) => searchDomains(v) ?? [])
    .filter((r) => r.available && (r.name.endsWith(".com") || r.name.endsWith(".eu")))
    .slice(0, count);
}

// --- Tax -------------------------------------------------------------------

/** The host's country in the sample: where domestic VAT applies. */
export const sellerCountry = "FR";

export interface Country {
  code: string;
  name: string;
  /** Standard VAT rate in basis points (2000 = 20%); 0 for no VAT. */
  vatBp: number;
  eu: boolean;
  /** Prefix of VAT numbers, when it differs from the code. */
  vatPrefix?: string;
}

export const countries: Country[] = [
  { code: "BE", name: "Belgium", vatBp: 2100, eu: true },
  { code: "FR", name: "France", vatBp: 2000, eu: true },
  { code: "DE", name: "Germany", vatBp: 1900, eu: true },
  { code: "IE", name: "Ireland", vatBp: 2300, eu: true },
  { code: "IT", name: "Italy", vatBp: 2200, eu: true },
  { code: "NL", name: "Netherlands", vatBp: 2100, eu: true },
  { code: "PL", name: "Poland", vatBp: 2300, eu: true },
  { code: "ES", name: "Spain", vatBp: 2100, eu: true },
  { code: "SE", name: "Sweden", vatBp: 2500, eu: true },
  { code: "CH", name: "Switzerland", vatBp: 810, eu: false, vatPrefix: "CHE" },
  { code: "GB", name: "United Kingdom", vatBp: 2000, eu: false },
  { code: "US", name: "United States", vatBp: 0, eu: false },
];

export function findCountry(code: string): Country {
  const country = countries.find((c) => c.code === code);
  if (!country) throw new Error(`unknown country ${code}`);
  return country;
}

/** A VAT number without spaces, dots or dashes, in capitals. */
export function normaliseVatNumber(text: string): string {
  return text.replace(/[\s.-]/g, "").toUpperCase();
}

/**
 * Whether a VAT number has the right shape for the country: its prefix and
 * 8 to 12 letters or digits. The real checkout asks VIES or HMRC.
 */
export function looksLikeVatNumber(countryCode: string, text: string): boolean {
  const country = countries.find((c) => c.code === countryCode);
  if (!country || country.vatBp === 0) return false;
  const prefix = country.vatPrefix ?? country.code;
  return new RegExp(`^${prefix}[0-9A-Z]{8,12}$`).test(normaliseVatNumber(text));
}

export type VatKind = "standard" | "reverse" | "none";

export interface Vat {
  kind: VatKind;
  rateBp: number;
  /** What the summary line says, such as "VAT (Germany, 19%)". */
  label: string;
}

function percent(bp: number): string {
  return `${(bp / 100).toLocaleString("en", { maximumFractionDigits: 2 })}%`;
}

/**
 * The VAT that applies to a buyer:
 * - people pay the rate of their own country (the EU's OSS rules);
 * - businesses with a VAT number in another country pay none: they account
 *   for it themselves (reverse charge);
 * - businesses in the host's country pay the host's rate.
 */
export function vatFor(countryCode: string, business: boolean, vatNumber: string): Vat {
  const country = findCountry(countryCode);
  if (country.vatBp === 0) return { kind: "none", rateBp: 0, label: "No VAT" };
  if (business && country.code !== sellerCountry && looksLikeVatNumber(country.code, vatNumber)) {
    return { kind: "reverse", rateBp: 0, label: "VAT (reverse charge)" };
  }
  return {
    kind: "standard",
    rateBp: country.vatBp,
    label: `VAT (${country.name}, ${percent(country.vatBp)})`,
  };
}

/** VAT on an amount, rounded to the nearest cent. */
export function vatOn(cents: number, rateBp: number): number {
  return Math.round((cents * rateBp) / 10000);
}

// --- Coupons and the summary -----------------------------------------------

/** Sample coupons: the share off the plan and add-ons for the first period. */
export const coupons: Record<string, { bp: number; label: string }> = {
  WELCOME10: { bp: 1000, label: "10% off the first period" },
};

export function findCoupon(code: string): { code: string; bp: number; label: string } | null {
  const key = code.trim().toUpperCase();
  const coupon = coupons[key];
  return coupon ? { code: key, ...coupon } : null;
}

export interface Order {
  plan: PlanId;
  period: Period;
  domain: DomainResult | null;
  addOns: AddOnId[];
  country: string;
  business: boolean;
  vatNumber: string;
  /** Only an applied, valid code. */
  coupon: string;
}

export interface Line {
  label: string;
  detail?: string;
  cents: number;
}

export interface Summary {
  lines: Line[];
  subtotalCents: number;
  vat: Vat & { cents: number };
  totalCents: number;
  /** What the plan and add-ons cost each period after the first, with VAT. */
  renewalCents: number;
}

/** The lines and totals of an order, as the summary shows them. */
export function summarise(order: Order): Summary {
  const plan = findPlan(order.plan);
  const periodName = order.period === "year" ? "yearly" : "monthly";
  const lines: Line[] = [
    { label: `${plan.name} hosting`, detail: periodName, cents: planPrice(plan, order.period) },
  ];
  for (const addOn of addOns) {
    if (!order.addOns.includes(addOn.id) || plan.includes?.includes(addOn.id)) continue;
    lines.push({
      label: addOn.name,
      detail: periodName,
      cents: addOn.monthlyCents * monthsCharged(order.period),
    });
  }
  const recurring = lines.reduce((sum, l) => sum + l.cents, 0);
  if (order.domain) {
    lines.push({ label: order.domain.name, detail: "first year", cents: order.domain.yearlyCents });
  }
  const coupon = findCoupon(order.coupon);
  if (coupon) {
    lines.push({
      label: `Coupon ${coupon.code}`,
      detail: coupon.label,
      cents: -Math.round((recurring * coupon.bp) / 10000),
    });
  }
  const subtotalCents = lines.reduce((sum, l) => sum + l.cents, 0);
  const vat = vatFor(order.country, order.business, order.vatNumber);
  const vatCents = vatOn(subtotalCents, vat.rateBp);
  return {
    lines,
    subtotalCents,
    vat: { ...vat, cents: vatCents },
    totalCents: subtotalCents + vatCents,
    renewalCents: recurring + vatOn(recurring, vat.rateBp),
  };
}
