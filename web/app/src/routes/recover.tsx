// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AuthService } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { RecoverForm } from "../components/RecoverForm.tsx";
import { useFragmentToken } from "../lib/fragment.ts";
import { isStaff } from "../lib/session.ts";

export const Route = createFileRoute("/recover")({ component: RecoverPage });

function RecoverPage() {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();

  async function recovered() {
    queryClient.removeQueries();
    const me = await createClient(AuthService, transport).getCurrentUser({});
    await navigate({
      to: isStaff(me) ? "/console/account" : "/panel/account",
      hash: "",
      replace: true,
    });
  }

  return (
    <AuthLayout title="Recover your account" intro="Lost your passkeys? Add a new one here.">
      <RecoverForm token={token} onRecovered={recovered} />
    </AuthLayout>
  );
}
