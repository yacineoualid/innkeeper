// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { QuestionsCard } from "../../components/ai/Questions.tsx";
import { AuditLog } from "../../components/audit/AuditLog.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/audit")({ component: AuditPage });

function AuditPage() {
  const me = useCurrentUser().data;
  return can(me, Permission.AuditRead) ? (
    <AuditLog>
      <QuestionsCard />
    </AuditLog>
  ) : (
    <Notice tone="warning">Your role does not include the audit log.</Notice>
  );
}
