// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { SetupForm } from "../components/SetupForm.tsx";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/setup")({ component: SetupPage });

function SetupPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();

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
