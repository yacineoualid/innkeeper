// SPDX-License-Identifier: AGPL-3.0-only

import { Card, Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ConsoleAdvice } from "../../components/advice/AdviceList.tsx";
import { useAi } from "../../lib/ai.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/advice")({ component: AdvicePage });

function AdvicePage() {
  const me = useCurrentUser().data;
  const ai = useAi(me);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Advice</h1>
        <p className="text-fg-muted">
          What is not right on the servers and in the projects, why that matters, and what to do.
        </p>
      </div>
      {can(me, Permission.NodesRead) ? (
        <Card title="What should be done">
          <ConsoleAdvice canManage={can(me, Permission.NodesManage)} canExplain={ai?.ready} />
        </Card>
      ) : (
        <Notice tone="warning">Your role does not include servers.</Notice>
      )}
    </div>
  );
}
