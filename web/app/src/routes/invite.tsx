// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { InviteAccept } from "../components/InviteAccept.tsx";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/invite")({ component: InvitePage });

function InvitePage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();

  async function joined() {
    queryClient.removeQueries();
    await navigate({ to: "/console", hash: "", replace: true });
  }

  return (
    <AuthLayout
      title="Join the team"
      intro="You were invited to help run this Innkeeper installation."
    >
      <InviteAccept token={token} onJoined={joined} />
    </AuthLayout>
  );
}
