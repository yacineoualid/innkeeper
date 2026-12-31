// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  OldCard,
  OldChoiceKind,
  OldOddKind,
  type OldProduct,
  type OldProductAnswer,
  OldProductKind,
  OldReason,
  OldThingKind,
  OldWord,
} from "@innkeeper/api";
import type { BadgeTone } from "@innkeeper/ui";
import { formatDay } from "./format.ts";

/** An amount as another billing program has it, such as "11.90", in words of the reader's. */
export function oldAmount(text: string, currency: string, locale?: string): string {
  if (text === "") return "";
  try {
    // The number is given as text, as nothing is to be rounded.
    return new Intl.NumberFormat(locale, { style: "currency", currency }).format(
      text as unknown as number,
    );
  } catch {
    return `${text} ${currency}`.trim(); // no currency that anybody knows
  }
}

/** A day of the other program's, which is the same one wherever the reader is. */
export function oldDay(t: Timestamp): string {
  return formatDay(timestampDate(t).toISOString().slice(0, 10));
}

/** The same with a plus before what is more. */
export function oldDifference(text: string, currency: string, locale?: string): string {
  const amount = oldAmount(text, currency, locale);
  return text.startsWith("-") || Number(text) === 0 ? amount : `+${amount}`;
}

/** One amount less another one, with four decimals at most, as text: both are exact. */
export function oldMinus(a: string, b: string): string {
  const units = (t: string) => {
    const [whole = "0", part = ""] = t.replace("-", "").split(".");
    const n = BigInt(whole) * 10_000n + BigInt(part.padEnd(4, "0").slice(0, 4));
    return t.startsWith("-") ? -n : n;
  };
  const d = units(a) - units(b);
  const n = d < 0n ? -d : d;
  const part = String(n % 10_000n)
    .padStart(4, "0")
    .replace(/0{1,2}$/, "");
  return `${d < 0n ? "-" : ""}${n / 10_000n}.${part}`;
}

export const oldWords: Record<OldWord, { label: string; tone: BadgeTone }> = {
  [OldWord.UNSPECIFIED]: { label: "", tone: "neutral" },
  [OldWord.COMES]: { label: "Comes along", tone: "success" },
  [OldWord.CHANGED]: { label: "Comes changed", tone: "info" },
  [OldWord.BEHIND]: { label: "Stays behind", tone: "neutral" },
  [OldWord.DECIDE]: { label: "To decide", tone: "lamp" },
  [OldWord.MOVED]: { label: "Is here", tone: "success" },
};

/** What became of somebody's card, in a few words; empty as long as nobody has asked. */
export const oldCards: Record<OldCard, string> = {
  [OldCard.UNSPECIFIED]: "",
  [OldCard.KEPT]: "pays with their card",
  [OldCard.THERE]: "had another way to pay here",
  [OldCard.NONE]: "has saved no card",
  [OldCard.ELSEWHERE]: "their card is at another service",
  [OldCard.GONE]: "their card is gone or has run out",
  [OldCard.TAKEN]: "another customer pays with their card",
};

/** Why the bills of a year are another sum here. */
export const oldReasons: Record<OldReason, { label: string; text: string }> = {
  [OldReason.UNSPECIFIED]: { label: "", text: "" },
  [OldReason.LEFT]: {
    label: "Left out",
    text: "It stays behind, or its cycle has no counterpart here.",
  },
  [OldReason.AGAIN]: {
    label: "Billed again",
    text: "WHMCS does not bill it any more, and you have said from when on Innkeeper does.",
  },
  [OldReason.YEARS]: {
    label: "Billed each year",
    text: "A domain that WHMCS bills for two or three years at a time is billed each year here, for its part of the price.",
  },
  [OldReason.DAYS]: {
    label: "The end of a month",
    text: "Whoever began on 31 January renews on 3 March there, and on 28 February here. So there can be a bill more or less within the year.",
  },
  [OldReason.TAX]: {
    label: "Another tax",
    text: "WHMCS takes another tax than Innkeeper would, or none. One of the two is right: look at Taxes, and at the clients.",
  },
  [OldReason.ASKED]: {
    label: "Tax in the USA",
    text: "Only your payment service knows it. It comes on top when the bill is written.",
  },
  [OldReason.CENTS]: {
    label: "Rounding",
    text: "WHMCS may round the tax of each line, and Innkeeper rounds that of the whole bill.",
  },
};

export const oldThings: Record<OldThingKind, string> = {
  [OldThingKind.UNSPECIFIED]: "",
  [OldThingKind.SERVICE]: "Service",
  [OldThingKind.ADDON]: "Addon",
  [OldThingKind.DOMAIN]: "Domain",
  [OldThingKind.ITEM]: "Billable item",
};

export const oldProductKinds: Record<OldProductKind, string> = {
  [OldProductKind.UNSPECIFIED]: "",
  [OldProductKind.PRODUCT]: "Product",
  [OldProductKind.ADDON]: "Addon",
  [OldProductKind.ITEMS]: "Entered by hand",
};

/** The tests of a database, in the order in which they are shown. */
export const oldTests = [
  {
    kind: OldOddKind.BILLS,
    of: "bills",
    text: "bills are the sum of their lines, their taxes and the credit",
  },
  { kind: OldOddKind.PAID, of: "paid", text: "paid bills were paid, no less and no more" },
  { kind: OldOddKind.CREDIT, of: "credit", text: "clients have the credit that the log says" },
  {
    kind: OldOddKind.AGAIN,
    of: "again",
    text: "bills of the last twelve months come out as they are, to the cent",
  },
  {
    kind: OldOddKind.DAYS,
    of: "days",
    text: "times, something renewed on the day on which we would expect it",
  },
  {
    kind: OldOddKind.LAST,
    of: "last",
    text: "clients would get their last regular bill again, from what they have today",
  },
] as const;

/** An answer for a product as the value of a choice, and the way back. */
export function productValue(a: OldProductAnswer | undefined): string {
  switch (a?.answer.case) {
    case "productId":
    case "planId":
    case "resellerPlanId":
      return `${a.answer.case}:${a.answer.value}`;
    case "other":
    case "behind":
      return a.answer.case;
    default:
      return "";
  }
}

export function productAnswer(value: string): OldProductAnswer["answer"] {
  const [kind, id = ""] = value.split(":");
  switch (kind) {
    case "productId":
    case "planId":
    case "resellerPlanId":
      return { case: kind, value: id };
    case "other":
    case "behind":
      return { case: kind, value: true };
    default:
      return { case: undefined };
  }
}

/** What a product there can become. */
export function choicesFor(
  p: Pick<OldProduct, "hosting" | "forResellers">,
  here: { id: string; name: string; kind: OldChoiceKind }[],
) {
  const of = (kind: OldChoiceKind) => here.filter((c) => c.kind === kind);
  const product = p.forResellers
    ? OldChoiceKind.RESELLING
    : p.hosting
      ? OldChoiceKind.HOSTING
      : OldChoiceKind.PRODUCT;
  return {
    products: of(product),
    plans: p.hosting && !p.forResellers ? of(OldChoiceKind.PLAN) : [],
    resellerPlans: p.forResellers ? of(OldChoiceKind.RESELLER_PLAN) : [],
  };
}
