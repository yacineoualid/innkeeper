// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { InvitationService } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { InviteAccept } from "../components/InviteAccept.tsx";
import { accountLanguage, accountWords } from "../lib/accountWords.ts";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/invite")({ component: InvitePage });

function InvitePage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();
  // Asked once: InviteAccept reads the same answer.
  const invitation = useQuery(
    InvitationService.method.getInvitation,
    { token },
    { enabled: token !== "" },
  );

  async function joined() {
    queryClient.removeQueries();
    await navigate({ to: "/", hash: "", replace: true });
  }

  const accept = <InviteAccept token={token} onJoined={joined} />;
  const order = invitation.data?.order;
  if (!order) {
    return (
      <AuthLayout title="You are invited" intro="Accept with a passkey: there is no password.">
        {accept}
      </AuthLayout>
    );
  }
  const language = accountLanguage(order.language);
  const w = accountWords[language];
  const confirms = invitation.data?.confirms;
  return (
    <div lang={language}>
      <AuthLayout
        title={confirms ? w.confirmTitle : w.title(order.host)}
        intro={confirms ? undefined : w.intro}
        plain
      >
        {accept}
      </AuthLayout>
    </div>
  );
}
