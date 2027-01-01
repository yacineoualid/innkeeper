// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { WithdrawalService } from "@innkeeper/api";
import { Link } from "@tanstack/react-router";
import { cancelLanguage } from "../lib/cancelWords.ts";
import { withdrawWords } from "../lib/withdrawWords.ts";

/**
 * Leads to the page on which consumers withdraw, at the foot of what customers see. § 356a BGB
 * wants it always there, and to stand out: so it has a border, which other links do not.
 */
export function WithdrawLink() {
  const { data } = useQuery(WithdrawalService.method.readWithdrawalPage, undefined, {
    staleTime: Number.POSITIVE_INFINITY,
  });
  if (!data?.offered) return null;
  const language = cancelLanguage(data.language);
  return (
    <Link
      to="/withdraw"
      lang={language}
      className="rounded-md border border-line-strong px-3 py-1.5 text-sm font-medium hover:text-primary-fg"
    >
      {withdrawWords[language].title}
    </Link>
  );
}
