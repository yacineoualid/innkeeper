// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { ConfirmAddress } from "../components/ConfirmAddress.tsx";
import { accountWords } from "../lib/accountWords.ts";
import { useFragmentToken } from "../lib/fragment.ts";
import { frontLanguage, languageIn } from "../lib/frontLanguage.ts";

export const Route = createFileRoute("/confirm")({
  component: ConfirmPage,
  validateSearch: languageIn,
});

/** Where the email leads that asks whose an address is. */
function ConfirmPage() {
  const token = useFragmentToken();
  const navigate = Route.useNavigate();
  const language = frontLanguage(Route.useSearch().language);
  return (
    <AuthLayout
      title={accountWords[language].confirmTitle}
      language={language}
      onLanguage={(l) => void navigate({ search: { language: l }, hash: true, replace: true })}
    >
      <ConfirmAddress token={token} language={language} />
    </AuthLayout>
  );
}
