// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { DeskSettings } from "../../components/support/DeskSettings.tsx";
import { Mailboxes } from "../../components/support/Mailboxes.tsx";
import { SavedAnswers } from "../../components/support/Saved.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/support/settings")({ component: HowItWorks });

/** What of the support is set once, and then left alone (ADR-0083). */
function HowItWorks() {
  const { can, staff } = useSide();
  const answers = can(Permission.SupportRead) && can(Permission.SupportAnswer);
  const sets = staff && can(Permission.SettingsManage);
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="How it works here" back={<Link to="/console/support">Tickets</Link>}>
        What you write often{sets && ", the mailboxes to which people write, and who can ask"}.
      </PageHead>
      {!answers && !sets && (
        <Notice tone="warning">Your role does not include answering tickets.</Notice>
      )}
      {answers && <SavedAnswers />}
      {sets && (
        <>
          <Mailboxes />
          <DeskSettings />
        </>
      )}
    </div>
  );
}
