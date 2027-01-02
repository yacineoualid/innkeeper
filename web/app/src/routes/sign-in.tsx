// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useRouter } from "@tanstack/react-router";
import { AuthLayout, useFoot } from "../components/AuthLayout.tsx";
import { Doorway, WhatIsAPasskey } from "../components/front/Doorway.tsx";
import { SignInForm } from "../components/SignInForm.tsx";
import { frontLanguage, languageIn } from "../lib/frontLanguage.ts";
import { at, type FrontLanguage } from "../lib/frontWords.ts";
import { afterSignIn } from "../lib/paths.ts";
import { wayInWords } from "../lib/wayInWords.ts";

interface SignInSearch {
  /** Where to go after sign-in: a path on this site. */
  redirect?: string;
  language?: FrontLanguage;
}

export const Route = createFileRoute("/sign-in")({
  validateSearch: (search: Record<string, unknown>): SignInSearch => {
    // Only local paths, so the page cannot send people to another site, and
    // never back to sign-in.
    const redirect = afterSignIn(search.redirect);
    return { ...(redirect ? { redirect } : {}), ...languageIn(search) };
  },
  component: SignInPage,
});

function SignInPage() {
  const { redirect, language: chosen } = Route.useSearch();
  const queryClient = useQueryClient();
  const router = useRouter();
  const navigate = Route.useNavigate();
  const language = frontLanguage(chosen);
  const { foot, host } = useFoot(language);
  const w = wayInWords[language];

  function done() {
    queryClient.removeQueries();
    router.history.replace(redirect ?? "/");
  }

  return (
    <AuthLayout
      language={language}
      onLanguage={(l) => void navigate({ search: { redirect, language: l }, replace: true })}
    >
      <Doorway title={w.hello} intro={w.behind(host)}>
        <SignInForm language={language} onSignedIn={done} />
        <WhatIsAPasskey language={language} />
        {foot?.shop && (
          <p className="text-center text-sm text-fg-muted">
            {w.notYet}{" "}
            <a
              href={at("/store", language)}
              className="font-medium text-primary-fg underline underline-offset-4"
            >
              {w.offer}
            </a>
          </p>
        )}
      </Doorway>
    </AuthLayout>
  );
}
