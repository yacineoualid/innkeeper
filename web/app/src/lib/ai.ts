// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  AiProvider,
  AiService,
  type GetCurrentUserResponse,
  QuestionKind,
  QuestionState,
} from "@innkeeper/api";
import { can, Permission } from "./session.ts";

/** Amounts of money come in millionths of a dollar. */
const dollar = 1_000_000n;

/** How it is with AI here; nothing for those who may not use it. */
export function useAi(me: GetCurrentUserResponse | undefined) {
  return useQuery(AiService.method.getAi, {}, { enabled: can(me, Permission.AiUse) }).data?.ai;
}

/** An amount, such as $4.20. */
export function dollars(amount: bigint): string {
  if (amount > 0n && amount < dollar / 100n) return "less than $0.01";
  return `$${amount / dollar}.${String((amount % dollar) / (dollar / 100n)).padStart(2, "0")}`;
}

/** An amount as it stands in a field, such as 0.075. */
export function amountText(amount: bigint): string {
  const rest = String(amount % dollar)
    .padStart(6, "0")
    .replace(/0+$/, "");
  return `${amount / dollar}${rest ? `.${rest}` : ""}`;
}

/** Reads an amount from a field, with a point or a comma; undefined if it is none. */
export function parseAmount(text: string): bigint | undefined {
  const m = /^\$?\s*(\d{1,6})(?:[.,](\d{1,6}))?$/.exec(text.trim());
  if (!m) return undefined;
  return BigInt(m[1] ?? "0") * dollar + BigInt((m[2] ?? "").padEnd(6, "0"));
}

const providers: Partial<Record<AiProvider, { name: string; prices?: string }>> = {
  [AiProvider.ANTHROPIC]: { name: "Anthropic", prices: "https://claude.com/pricing#api" },
  [AiProvider.OPENAI]: { name: "OpenAI", prices: "https://openai.com/api/pricing/" },
  [AiProvider.GOOGLE]: { name: "Google", prices: "https://ai.google.dev/gemini-api/docs/pricing" },
  [AiProvider.MISTRAL]: { name: "Mistral", prices: "https://mistral.ai/pricing" },
  [AiProvider.OPENAI_COMPATIBLE]: { name: "your own machine" },
};

/** Who gets what is asked. */
export function providerName(p: AiProvider): string {
  return providers[p]?.name ?? "the provider";
}

/** Where a provider says what its models cost. */
export function pricePage(p: AiProvider): string | undefined {
  return providers[p]?.prices;
}

const kinds: Record<QuestionKind, string> = {
  [QuestionKind.UNSPECIFIED]: "Asked",
  [QuestionKind.TRY]: "Tried",
  [QuestionKind.QUESTION]: "Asked",
  [QuestionKind.ADVICE]: "Advice explained",
  [QuestionKind.DRAFT]: "Answer drafted",
  [QuestionKind.FIRST_LOOK]: "New ticket read",
  [QuestionKind.SUMMARY]: "Ticket summed up",
  [QuestionKind.HELP_PAGE]: "Help page drafted",
  [QuestionKind.NAMES]: "Names for a domain found",
};

export function questionKind(k: QuestionKind): string {
  return kinds[k] ?? kinds[QuestionKind.UNSPECIFIED];
}

const states: Record<QuestionState, string> = {
  [QuestionState.UNSPECIFIED]: "",
  [QuestionState.OPEN]: "goes on",
  [QuestionState.ANSWERED]: "answered",
  [QuestionState.FAILED]: "no answer",
};

export function questionState(s: QuestionState): string {
  return states[s] ?? "";
}
