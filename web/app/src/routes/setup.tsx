// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { formCard } from "../components/front/Doorway.tsx";
import { FirstRun } from "../components/setup/FirstRun.tsx";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/setup")({ component: SetupPage });

function SetupPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();

  async function done() {
    queryClient.removeQueries();
    await navigate({ to: "/console/setup", hash: "", replace: true });
  }

  return (
    <AuthLayout title="Set up Innkeeper">
      <div className={formCard}>
        <FirstRun token={token} onCreated={done} />
      </div>
    </AuthLayout>
  );
}
