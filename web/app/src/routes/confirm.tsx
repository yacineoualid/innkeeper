// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { ConfirmAddress } from "../components/ConfirmAddress.tsx";
import { accountLanguage, accountWords } from "../lib/accountWords.ts";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/confirm")({
  component: ConfirmPage,
  validateSearch: (search: Record<string, unknown>): { language?: string } =>
    typeof search.language === "string" ? { language: search.language } : {},
});

/** Where the email leads that asks whose an address is. */
function ConfirmPage() {
  const token = useFragmentToken();
  const language = accountLanguage(Route.useSearch().language);
  return (
    <div lang={language}>
      <AuthLayout title={accountWords[language].confirmTitle} plain>
        <ConfirmAddress token={token} language={language} />
      </AuthLayout>
    </div>
  );
}
