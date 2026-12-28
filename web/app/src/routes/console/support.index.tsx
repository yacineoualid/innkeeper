// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Desk } from "../../components/support/Desk.tsx";
import { DeskSettings } from "../../components/support/DeskSettings.tsx";
import { Mailboxes } from "../../components/support/Mailboxes.tsx";
import { SavedAnswers } from "../../components/support/Saved.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/support/")({ component: SupportPage });

/** The support desk. */
function SupportPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Support</h1>
        <p className="text-fg-muted">
          What your customers ask, and what you answer.{" "}
          {can(me, Permission.SupportRead) && (
            <Link to="/console/support/numbers" className="underline underline-offset-4">
              How it goes, in numbers
            </Link>
          )}
        </p>
      </div>
      {can(me, Permission.SupportRead) ? (
        <>
          <Desk canAnswer={can(me, Permission.SupportAnswer)} />
          {can(me, Permission.SupportAnswer) && <SavedAnswers />}
          {can(me, Permission.SettingsManage) && (
            <>
              <Mailboxes />
              <DeskSettings />
            </>
          )}
        </>
      ) : (
        <Notice tone="warning">Your role does not include tickets.</Notice>
      )}
    </div>
  );
}
