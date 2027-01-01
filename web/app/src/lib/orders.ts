// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type Order, OrderMoney, OrderState } from "@innkeeper/api";
import type { BadgeTone } from "@innkeeper/ui";
import { inWords } from "./format.ts";

/** What became of an order, for the staff. */
export const orderStates: Record<OrderState, { label: string; tone: BadgeTone }> = {
  [OrderState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [OrderState.OPEN]: { label: "Not paid", tone: "neutral" },
  [OrderState.MOVING]: { label: "Debit on its way", tone: "info" },
  [OrderState.WAITING]: { label: "Waits for a transfer", tone: "info" },
  [OrderState.ACCEPTED]: { label: "Accepted", tone: "success" },
  [OrderState.LAPSED]: { label: "Lapsed", tone: "neutral" },
  [OrderState.DROPPED]: { label: "Nobody paid", tone: "neutral" },
  [OrderState.ODD]: { label: "Look at it", tone: "danger" },
  [OrderState.REVIEW]: { label: "Waits for you", tone: "lamp" },
  [OrderState.REFUSED]: { label: "Not accepted", tone: "neutral" },
};

const moneyBack: Record<OrderMoney, string> = {
  [OrderMoney.UNSPECIFIED]: "",
  [OrderMoney.DUE]: "The money goes back as soon as it is here, or as Stripe answers.",
  [OrderMoney.DONE]: "The money is on its way back.",
  [OrderMoney.FAILED]: "The money did not go back. Look at it at Stripe:",
};

/** How it was ordered and paid, in a few words each. */
export const howOrdered = (o: Order): string[] =>
  [
    o.voucher && `with ${o.voucher}`,
    o.transfer && "by transfer",
    o.registers && `with the domain ${o.registers}`,
    o.again && "in the panel, by a customer",
    o.trial && "without real money",
  ].filter((t): t is string => !!t);

/** What else one has to know of it: what did not work, and what is still to come. */
export function newsOf(o: Order): string[] {
  const all: string[] = [];
  if (o.state === OrderState.REFUSED && o.moneyBack !== OrderMoney.UNSPECIFIED) {
    all.push([moneyBack[o.moneyBack], o.moneyProblem].filter(Boolean).join(" "));
  }
  const went = o.problem || o.refusal;
  if (went) all.push(went);
  if (o.siteWaits) {
    all.push(
      o.siteProblem ? `Its site is not there yet: ${o.siteProblem}` : "Its site is being made.",
    );
  }
  return all;
}

const week = 7 * 86_400_000;

/** How many wait for somebody, and how many came lately. */
export function ordersText(all: readonly Order[], now = new Date()): string {
  const waits = all.filter((o) => o.state === OrderState.REVIEW).length;
  const came = all.filter(
    (o) => o.createdAt && now.getTime() - timestampDate(o.createdAt).getTime() < week,
  ).length;
  const first =
    waits === 0
      ? "None waits for you."
      : waits === 1
        ? "One waits for your word."
        : `${inWords(waits)} wait for your word.`;
  return `${first} ${inWords(came)} came in the last seven days.`;
}
