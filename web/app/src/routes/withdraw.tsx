// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { WithdrawalService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { WithdrawForm } from "../components/WithdrawForm.tsx";
import { cancelLanguage } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { withdrawWords } from "../lib/withdrawWords.ts";

interface Search {
  language?: "en" | "de";
  /** The number of an order, from its email. */
  order?: string;
}

export const Route = createFileRoute("/withdraw")({
  validateSearch: (search: Record<string, unknown>): Search => ({
    ...(search.language === "en" || search.language === "de" ? { language: search.language } : {}),
    ...(typeof search.order === "string" && /^[\w-]{1,20}$/.test(search.order)
      ? { order: search.order }
      : {}),
  }),
  component: WithdrawPage,
});

/** Withdraws from contracts without signing in (ADR-0051). */
function WithdrawPage() {
  const { language: chosen, order } = Route.useSearch();
  const { data, error } = useQuery(WithdrawalService.method.readWithdrawalPage);
  const language = cancelLanguage(chosen, data?.language);
  const w = withdrawWords[language];
  return (
    <div lang={language}>
      <AuthLayout title={w.title} intro={data?.offered ? w.intro(data.host) : undefined} plain>
        <div className="flex flex-col gap-6">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {!error && !data && <p className="text-fg-muted">{w.loading}</p>}
          {data && !data.offered && <Notice tone="info">{w.none}</Notice>}
          {data?.offered && <WithdrawForm language={language} contract={order} />}
          {data?.offered && (
            <p className="text-sm text-fg-muted">
              {w.late}{" "}
              <Link to="/cancel" search={{ language }} className="underline underline-offset-4">
                {w.cancel}
              </Link>
            </p>
          )}
          <p className="flex gap-4 text-sm">
            {(["de", "en"] as const).map((l) => (
              <Link
                key={l}
                to="/withdraw"
                search={{ language: l, order }}
                lang={l}
                aria-current={l === language ? "true" : undefined}
                className={
                  l === language ? "font-medium" : "text-fg-muted underline underline-offset-4"
                }
              >
                {l === "de" ? "Deutsch" : "English"}
              </Link>
            ))}
          </p>
        </div>
      </AuthLayout>
    </div>
  );
}
