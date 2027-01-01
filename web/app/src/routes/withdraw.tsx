// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { WithdrawalService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { WithdrawForm } from "../components/WithdrawForm.tsx";
import { cancelLanguage } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { languageIn } from "../lib/frontLanguage.ts";
import { withdrawWords } from "../lib/withdrawWords.ts";

interface Search {
  language?: "en" | "de";
  /** The number of an order, from its email. */
  order?: string;
}

export const Route = createFileRoute("/withdraw")({
  validateSearch: (search: Record<string, unknown>): Search => ({
    ...languageIn(search),
    ...(typeof search.order === "string" && /^[\w-]{1,20}$/.test(search.order)
      ? { order: search.order }
      : {}),
  }),
  component: WithdrawPage,
});

/** Withdraws from contracts without signing in (ADR-0051). */
function WithdrawPage() {
  const { language: chosen, order } = Route.useSearch();
  const navigate = Route.useNavigate();
  const { data, error } = useQuery(WithdrawalService.method.readWithdrawalPage);
  const language = cancelLanguage(chosen, data?.language);
  const w = withdrawWords[language];
  return (
    <AuthLayout
      title={w.title}
      intro={data?.offered ? w.intro(data.host) : undefined}
      language={language}
      onLanguage={(l) => void navigate({ search: { language: l, order }, replace: true })}
      wide
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!error && !data && <p className="text-fg-muted">{w.loading}</p>}
      {data && !data.offered && <Notice tone="info">{w.none}</Notice>}
      {data?.offered && <WithdrawForm language={language} contract={order} />}
      {data?.offered && (
        <p className="text-center text-sm text-fg-muted">
          {w.late}{" "}
          <Link to="/cancel" search={{ language }} className="underline underline-offset-4">
            {w.cancel}
          </Link>
        </p>
      )}
    </AuthLayout>
  );
}
