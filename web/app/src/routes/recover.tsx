// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { RecoverForm } from "../components/RecoverForm.tsx";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/recover")({ component: RecoverPage });

function RecoverPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();

  async function recovered() {
    queryClient.removeQueries();
    await navigate({ to: "/console/account", hash: "", replace: true });
  }

  return (
    <AuthLayout title="Recover your account" intro="Lost your passkeys? Add a new one here.">
      <RecoverForm token={token} onRecovered={recovered} />
    </AuthLayout>
  );
}
