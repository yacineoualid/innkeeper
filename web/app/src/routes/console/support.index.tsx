// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Desk } from "../../components/support/Desk.tsx";
import { DeskSettings } from "../../components/support/DeskSettings.tsx";
import { Mailboxes } from "../../components/support/Mailboxes.tsx";
import { SavedAnswers } from "../../components/support/Saved.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/support/")({
  component: SupportPage,
  // To write to a customer, about a project.
  validateSearch: (search): { to?: string; about?: string; write?: boolean } => ({
    ...(typeof search.to === "string" && { to: search.to }),
    ...(typeof search.about === "string" && { about: search.about }),
    ...(search.write === true && { write: true }),
  }),
});

/** The support desk. */
function SupportPage() {
  const { can, staff } = useSide();
  const { to, about, write } = Route.useSearch();
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Tickets</h1>
        <p className="text-fg-muted">
          What your customers ask, and what you answer.{" "}
          {staff && can(Permission.SupportRead) && (
            <Link to="/console/support/numbers" className="underline underline-offset-4">
              How it goes, in numbers
            </Link>
          )}
        </p>
      </div>
      {can(Permission.SupportRead) ? (
        <>
          <Desk
            canAnswer={can(Permission.SupportAnswer)}
            writeTo={to || write ? { customerId: to ?? "", projectId: about ?? "" } : undefined}
          />
          {can(Permission.SupportAnswer) && <SavedAnswers />}
          {can(Permission.SettingsManage) && (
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
