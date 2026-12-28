// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { HelpEditor } from "../../components/answers/HelpEditor.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

/** An answer in a ticket with which a new page begins. */
interface Search {
  ticket?: string;
  message?: string;
}

export const Route = createFileRoute("/console/answers/{-$pageId}")({
  validateSearch: ({ ticket, message }: Record<string, unknown>): Search =>
    typeof ticket === "string" && typeof message === "string" ? { ticket, message } : {},
  component: AnswersPage,
});

/** What the host writes for many at once (ADR-0055). */
function AnswersPage() {
  const me = useCurrentUser().data;
  const { pageId } = Route.useParams();
  const { ticket, message } = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Help pages</h1>
        <p className="text-fg-muted">Answers for those who then need not ask.</p>
      </div>
      {can(me, Permission.AnswersManage) ? (
        <HelpEditor
          pageId={pageId}
          from={ticket && message ? { ticket, message } : undefined}
          onList={() =>
            navigate({
              to: "/console/answers/{-$pageId}",
              params: { pageId: undefined },
              search: {},
              // The page itself has asked already.
              ignoreBlocker: true,
            })
          }
        />
      ) : (
        <Notice tone="warning">Your role does not include writing for customers.</Notice>
      )}
    </div>
  );
}
