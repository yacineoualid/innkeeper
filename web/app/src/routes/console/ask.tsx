// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, Skeleton } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Ask } from "../../components/ai/Ask.tsx";
import { useAi } from "../../lib/ai.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/ask")({ component: AskPage });

function AskPage() {
  const me = useCurrentUser().data;
  const ai = useAi(me);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Ask</h1>
        <p className="text-fg-muted">
          A language model looks at your servers and projects, and says what it finds.
        </p>
      </div>
      {!can(me, Permission.AiUse) ? (
        <Notice tone="warning">Your role does not include asking the AI.</Notice>
      ) : !ai ? (
        <Skeleton className="h-40" />
      ) : ai.ready ? (
        <Ask ai={ai} />
      ) : (
        <Notice tone="info">
          There is nobody to ask: {ai.missing}.{" "}
          <Link to="/console/settings" hash="ai" className="underline underline-offset-4">
            Settings
          </Link>
        </Notice>
      )}
    </div>
  );
}
