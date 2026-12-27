// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CancellationService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { CancelForm } from "../components/CancelForm.tsx";
import { cancelLanguage, cancelWords } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";

export const Route = createFileRoute("/cancel")({
  validateSearch: (search: Record<string, unknown>): { language?: "en" | "de" } =>
    search.language === "en" || search.language === "de" ? { language: search.language } : {},
  component: CancelPage,
});

/** Ends contracts without signing in (ADR-0048). */
function CancelPage() {
  const { language: chosen } = Route.useSearch();
  const { data, error } = useQuery(CancellationService.method.readCancellationPage);
  const language = cancelLanguage(chosen, data?.language);
  const w = cancelWords[language];
  return (
    <div lang={language}>
      <AuthLayout title={w.title} intro={data?.offered ? w.intro(data.host) : undefined} plain>
        <div className="flex flex-col gap-6">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {!error && !data && <p className="text-fg-muted">{w.loading}</p>}
          {data && !data.offered && <Notice tone="info">{w.none}</Notice>}
          {data?.offered && <CancelForm language={language} />}
          <p className="flex gap-4 text-sm">
            {(["de", "en"] as const).map((l) => (
              <Link
                key={l}
                to="/cancel"
                search={{ language: l }}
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
