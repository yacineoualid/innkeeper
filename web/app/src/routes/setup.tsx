// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useLocation, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { SetupForm } from "../components/SetupForm.tsx";

export const Route = createFileRoute("/setup")({ component: SetupPage });

function SetupPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  // The token is in the URL fragment, which the browser never sends to a
  // server. Read through the router, so a link opened in a tab that already
  // shows this page (a fragment-only change) is seen too.
  const hash = useLocation({ select: (l) => l.hash });
  const token = new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";

  async function done() {
    queryClient.removeQueries();
    await navigate({ to: "/console", hash: "", replace: true });
  }

  return (
    <AuthLayout
      title="Set up Innkeeper"
      intro="Create the first administrator. This account owns the installation and can invite others later."
    >
      <SetupForm token={token} onCreated={done} />
    </AuthLayout>
  );
}
