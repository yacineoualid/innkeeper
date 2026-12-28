// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { NewsEditor } from "../../components/answers/NewsEditor.tsx";
import { AnswersHead } from "../../components/answers/Sections.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/answers/news")({ component: NewsPage });

function NewsPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <AnswersHead current="news" />
      {can(me, Permission.AnswersManage) ? (
        <NewsEditor />
      ) : (
        <Notice tone="warning">Your role does not include writing for customers.</Notice>
      )}
    </div>
  );
}
