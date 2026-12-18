// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useRouter } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { SignInForm } from "../components/SignInForm.tsx";
import { afterSignIn } from "../lib/paths.ts";

interface SignInSearch {
  /** Where to go after sign-in: a path on this site. */
  redirect?: string;
}

export const Route = createFileRoute("/sign-in")({
  validateSearch: (search: Record<string, unknown>): SignInSearch => {
    // Only local paths, so the page cannot send people to another site, and
    // never back to sign-in.
    const redirect = afterSignIn(search.redirect);
    return redirect ? { redirect } : {};
  },
  component: SignInPage,
});

function SignInPage() {
  const { redirect } = Route.useSearch();
  const queryClient = useQueryClient();
  const router = useRouter();

  function done() {
    queryClient.removeQueries();
    router.history.replace(redirect ?? "/console");
  }

  return (
    <AuthLayout title="Sign in" intro="Use the passkey you created for this panel.">
      <SignInForm onSignedIn={done} />
    </AuthLayout>
  );
}
