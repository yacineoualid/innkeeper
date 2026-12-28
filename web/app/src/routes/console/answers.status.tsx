// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AnswersHead } from "../../components/answers/Sections.tsx";
import { StatusDesk } from "../../components/answers/StatusDesk.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/answers/status")({ component: StatusSection });

function StatusSection() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <AnswersHead current="status" />
      {can(me, Permission.AnswersManage) ? (
        <StatusDesk />
      ) : (
        <Notice tone="warning">Your role does not include writing for customers.</Notice>
      )}
    </div>
  );
}
