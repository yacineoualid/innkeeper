// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { ReportPageService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { ReportContactList, ReportForm } from "../components/ReportForm.tsx";
import { cancelLanguage } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { reportWords } from "../lib/reportWords.ts";

export const Route = createFileRoute("/report")({
  validateSearch: (
    search: Record<string, unknown>,
  ): { language?: "en" | "de"; address?: string } => ({
    ...(search.language === "en" || search.language === "de" ? { language: search.language } : {}),
    ...(typeof search.address === "string" ? { address: search.address.slice(0, 2000) } : {}),
  }),
  component: ReportPage,
});

/** Reports something that is hosted here, without signing in (ADR-0052). */
function ReportPage() {
  const { language: chosen, address } = Route.useSearch();
  const { data, error } = useQuery(ReportPageService.method.readReportPage);
  const language = cancelLanguage(chosen, data?.language);
  const w = reportWords[language];
  return (
    <div lang={language}>
      <AuthLayout
        title={w.title}
        intro={data?.offered ? w.intro(data.host || w.us) : undefined}
        plain
      >
        <div className="flex flex-col gap-6">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {!error && !data && <p className="text-fg-muted">{w.loading}</p>}
          {data && !data.offered && <Notice tone="info">{w.none}</Notice>}
          {data?.offered && <ReportForm language={language} usa={data.usa} address={address} />}
          {data?.offered && <ReportContactList page={data} language={language} />}
          <p className="flex gap-4 text-sm">
            {(["de", "en"] as const).map((l) => (
              <Link
                key={l}
                to="/report"
                search={{ language: l, address }}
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
