// SPDX-License-Identifier: AGPL-3.0-only

import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "../components/AuthLayout.tsx";
import { EnterByLink } from "../components/EnterByLink.tsx";
import { useFragmentToken } from "../lib/fragment.ts";

export const Route = createFileRoute("/enter")({ component: EnterPage });

/** Where somebody arrives who clicked in the program in which they ordered (ADR-0065). */
function EnterPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const token = useFragmentToken();

  async function entered(projectId: string) {
    queryClient.removeQueries();
    await navigate({
      to: "/panel/projects/$projectId/{-$section}/{-$item}/{-$part}",
      params: { projectId, section: undefined },
      hash: "",
      replace: true,
    });
  }

  return (
    <AuthLayout title="Opening your panel" plain>
      <EnterByLink token={token} onEntered={entered} />
    </AuthLayout>
  );
}
