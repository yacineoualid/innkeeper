// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CancellationService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { CancelForm } from "../components/CancelForm.tsx";
import { cancelLanguage, cancelWords } from "../lib/cancelWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { languageIn } from "../lib/frontLanguage.ts";

export const Route = createFileRoute("/cancel")({
  validateSearch: languageIn,
  component: CancelPage,
});

/** Ends contracts without signing in (ADR-0048). */
function CancelPage() {
  const { language: chosen } = Route.useSearch();
  const navigate = Route.useNavigate();
  const { data, error } = useQuery(CancellationService.method.readCancellationPage);
  const language = cancelLanguage(chosen, data?.language);
  const w = cancelWords[language];
  return (
    <AuthLayout
      title={w.title}
      intro={data?.offered ? w.intro(data.host) : undefined}
      language={language}
      onLanguage={(l) => void navigate({ search: { language: l }, replace: true })}
      wide
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!error && !data && <p className="text-fg-muted">{w.loading}</p>}
      {data && !data.offered && <Notice tone="info">{w.none}</Notice>}
      {data?.offered && <CancelForm language={language} />}
    </AuthLayout>
  );
}
