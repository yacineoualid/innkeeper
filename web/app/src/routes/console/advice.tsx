// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AdvicePage } from "../../components/advice/AdvicePage.tsx";
import { useAi } from "../../lib/ai.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/advice")({ component: Advice });

function Advice() {
  const me = useCurrentUser().data;
  const ai = useAi(me);
  return can(me, Permission.NodesRead) ? (
    <AdvicePage canManage={can(me, Permission.NodesManage)} canExplain={ai?.ready} />
  ) : (
    <Notice tone="warning">Your role does not include servers.</Notice>
  );
}
