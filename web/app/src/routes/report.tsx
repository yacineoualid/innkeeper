// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { ReportPageService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { ReportContactList, ReportForm } from "../components/ReportForm.tsx";
import { cancelLanguage } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { languageIn } from "../lib/frontLanguage.ts";
import { reportWords } from "../lib/reportWords.ts";

export const Route = createFileRoute("/report")({
  validateSearch: (
    search: Record<string, unknown>,
  ): { language?: "en" | "de"; address?: string } => ({
    ...languageIn(search),
    ...(typeof search.address === "string" ? { address: search.address.slice(0, 2000) } : {}),
  }),
  component: ReportPage,
});

/** Reports something that is hosted here, without signing in (ADR-0052). */
function ReportPage() {
  const { language: chosen, address } = Route.useSearch();
  const navigate = Route.useNavigate();
  const { data, error } = useQuery(ReportPageService.method.readReportPage);
  const language = cancelLanguage(chosen, data?.language);
  const w = reportWords[language];
  return (
    <AuthLayout
      title={w.title}
      intro={data?.offered ? w.intro(data.host || w.us) : undefined}
      language={language}
      onLanguage={(l) => void navigate({ search: { language: l, address }, replace: true })}
      wide
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!error && !data && <p className="text-fg-muted">{w.loading}</p>}
      {data && !data.offered && <Notice tone="info">{w.none}</Notice>}
      {data?.offered && <ReportForm language={language} usa={data.usa} address={address} />}
      {data?.offered && <ReportContactList page={data} language={language} />}
    </AuthLayout>
  );
}
