// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link, Outlet, useLocation, useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { AreaShell } from "../../components/AreaShell.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { UserMenu } from "../../components/UserMenu.tsx";
import { errorMessage, isUnauthenticated } from "../../lib/errors.ts";
import { consoleNav } from "../../lib/nav.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useInstallation } from "../../lib/setup.ts";

export const Route = createFileRoute("/console")({ component: ConsoleLayout });

/** The Admin console frame. Only signed-in users see it. */
function ConsoleLayout() {
  const { data, error, isPending } = useCurrentUser();
  const installation = useInstallation();
  const navigate = useNavigate();
  const path = useLocation({ select: (l) => l.pathname });
  const signedOut = isUnauthenticated(error);

  // Send people who are not signed in (or whose session ended) to sign-in,
  // then back here. Runs once per change; a <Navigate> element would run on
  // every render and loop while the location changes.
  useEffect(() => {
    if (!signedOut) return;
    const here = window.location.pathname + window.location.search;
    // Signing out leaves the console for sign-in, and the last check of the
    // user can end after that: then there is nothing to come back to.
    if (!here.startsWith("/console")) return;
    void navigate({ to: "/sign-in", search: { redirect: here }, replace: true });
  }, [signedOut, navigate]);

  if (signedOut) return null;
  if (error) {
    return (
      <div className="mx-auto max-w-md px-6 py-24">
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </div>
    );
  }
  if (isPending || !data.user) {
    return (
      <p role="status" className="px-6 py-24 text-center text-fg-muted">
        Loading…
      </p>
    );
  }
  return (
    <StepUpProvider>
      <AreaShell
        area="Admin console"
        nav={consoleNav(data, installation.data)}
        account={<UserMenu user={data.user} />}
      >
        {installation.data &&
          !installation.data.setupFinished &&
          path !== "/console" &&
          path !== "/console/setup" && (
            <div className="mb-6">
              <Notice tone="info">
                Setup is not finished.{" "}
                {can(data, Permission.SettingsManage) ? (
                  <Link to="/console/setup" className="underline underline-offset-4">
                    Continue setup
                  </Link>
                ) : (
                  "An owner or a system administrator needs to finish it."
                )}
              </Notice>
            </div>
          )}
        <Outlet />
      </AreaShell>
    </StepUpProvider>
  );
}
