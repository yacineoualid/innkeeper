// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { InvitationService } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { InviteAccept } from "../components/InviteAccept.tsx";
import { useFragmentToken } from "../lib/fragment.ts";
import { frontLanguage, languageIn } from "../lib/frontLanguage.ts";

export const Route = createFileRoute("/invite")({
  validateSearch: languageIn,
  component: InvitePage,
});

function InvitePage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();
  const { language: chosen } = Route.useSearch();
  // Asked once: InviteAccept reads the same answer.
  const invitation = useQuery(
    InvitationService.method.getInvitation,
    { token },
    { enabled: token !== "" },
  );
  // Whoever ordered reads on in the language in which they did.
  const language = frontLanguage(chosen, invitation.data?.order?.language);

  async function joined() {
    queryClient.removeQueries();
    await navigate({ to: "/", hash: "", replace: true });
  }

  return (
    <AuthLayout
      language={language}
      // The link is behind the #, and stays there.
      onLanguage={(l) =>
        void navigate({ to: "/invite", search: { language: l }, hash: true, replace: true })
      }
    >
      <InviteAccept token={token} language={language} onJoined={joined} />
    </AuthLayout>
  );
}
