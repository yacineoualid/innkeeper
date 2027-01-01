// SPDX-License-Identifier: AGPL-3.0-only

import { type Need, NeedKind, TermsRole } from "@innkeeper/api";
import type { SalesSection } from "./sales.ts";
import type { SettingGroup } from "./settings.ts";

/** What each of a shop's needs is called, why it is one, and where to see to it. */
type About = {
  label: string;
  why: string;
  /** Nowhere, if it is up to somebody else. */
  to?:
    | { section: SalesSection }
    | { page: "/console/settings" | "/console/servers" | "/console/brands"; hash?: SettingGroup };
  fix: string;
};

const seller = { section: "seller" } as const;
const terms = { section: "terms" } as const;

const about: Record<number, About> = {
  [NeedKind.SELLER]: {
    label: "Who sells",
    why: "With an address at which customers reach you.",
    to: seller,
    fix: "Seller",
  },
  [NeedKind.TAXES]: {
    label: "Taxes",
    why: "How you stand with the tax office decides what a price contains.",
    to: { section: "taxes" },
    fix: "Taxes",
  },
  [NeedKind.PRODUCT]: {
    label: "Something to sell",
    why: "Hosting on sale, with a price in your currency.",
    to: { section: "products" },
    fix: "Products",
  },
  [NeedKind.PAYMENT]: {
    label: "A way to pay",
    why: "Your bank account on the bills, or cards and direct debits with Stripe.",
    to: { section: "ways-to-pay" },
    fix: "Ways to pay",
  },
  [NeedKind.EMAIL]: {
    label: "Emails",
    why: "The law wants each order confirmed by email.",
    to: { page: "/console/settings", hash: "email" },
    fix: "Settings",
  },
  [NeedKind.ADDRESS]: {
    label: "An address of its own",
    why: "People who have never been here see no warning of their browser.",
    to: { page: "/console/settings", hash: "installation" },
    fix: "Settings",
  },
  [NeedKind.SERVER]: {
    label: "A server for the sites",
    why: "New sites are made at once.",
    to: { page: "/console/servers" },
    fix: "Servers",
  },
  [NeedKind.TERMS]: {
    label: "Terms of service",
    why: "Customers agree to them with their order.",
    to: terms,
    fix: "Terms",
  },
  [NeedKind.PRIVACY]: {
    label: "Privacy notice",
    why: "Which data you keep, what for, and for how long.",
    to: terms,
    fix: "Terms",
  },
  [NeedKind.WITHDRAWAL]: {
    label: "Withdrawal within 14 days",
    why: "How consumers in the EU and the UK withdraw. There is a model text of the EU.",
    to: terms,
    fix: "Terms",
  },
  [NeedKind.PROVIDER]: {
    label: "Who you are",
    why: "Name, address, register and VAT number, on every page of the shop.",
    to: terms,
    fix: "Terms",
  },
  [NeedKind.DATA]: {
    label: "Agreement on processing data",
    why: "Customers' sites hold data of other people. In the EU and the UK, that needs a contract.",
    to: terms,
    fix: "Terms",
  },
  [NeedKind.ACCESSIBILITY]: {
    label: "Accessibility",
    why: "In the EU, shops say how people with disabilities can use them. Very small firms need not.",
    to: terms,
    fix: "Terms",
  },
  [NeedKind.LANGUAGES]: {
    label: "German and English",
    why: "The shop has both. What is there in one only is shown in that one.",
    to: { section: "products" },
    fix: "Products",
  },
  [NeedKind.RENEWALS]: {
    label: "Bills that come by themselves",
    why: "So nobody has to think of each month's bills.",
    to: { section: "renewals" },
    fix: "Renewals",
  },
  [NeedKind.SITE_ADDRESSES]: {
    label: "Addresses for new sites",
    why: "Below a domain of yours, until customers have their own.",
    to: { page: "/console/settings", hash: "installation" },
    fix: "Settings",
  },
  [NeedKind.PREPARED]: {
    label: "A server that is ready",
    why: "PHP, MariaDB and WordPress’s tool are there before the first order comes.",
    to: { page: "/console/servers" },
    fix: "Servers",
  },
  [NeedKind.BACKUPS]: {
    label: "A place for backups",
    why: "Customers expect that somebody has a copy of their site.",
    to: { page: "/console/settings", hash: "backups" },
    fix: "Settings",
  },
};

/** What is up to somebody else if a reseller sells, or is elsewhere (ADR-0069). */
const ofReseller: Record<number, Pick<About, "to" | "fix">> = {
  [NeedKind.EMAIL]: { fix: "That is up to your host: ask them." },
  [NeedKind.SERVER]: { fix: "That is up to your host: ask them." },
  [NeedKind.ADDRESS]: { to: { page: "/console/brands" }, fix: "Name and look" },
  [NeedKind.SITE_ADDRESSES]: { fix: "Enter one below." },
};

/** One that a newer control plane knows, and this page does not, has only its own words. */
export const needAbout = (need: Need, reseller = false): About | undefined => {
  const known = about[need.kind];
  const theirs = ofReseller[need.kind];
  return known && reseller && theirs ? { ...known, to: undefined, ...theirs } : known;
};

/** What each of the host's texts can be, in the order of the form. */
export const termsRoles = [
  { value: TermsRole.TERMS, label: "Terms of service" },
  { value: TermsRole.PRIVACY, label: "Privacy notice" },
  { value: TermsRole.WITHDRAWAL, label: "Withdrawal within 14 days" },
  { value: TermsRole.PROVIDER, label: "Who you are" },
  { value: TermsRole.DATA, label: "Agreement on processing data" },
  { value: TermsRole.ACCESSIBILITY, label: "Accessibility" },
  { value: TermsRole.OTHER, label: "Something else" },
];

export const termsRoleLabel = (role: TermsRole) =>
  termsRoles.find((r) => r.value === role)?.label ?? "Something else";
