// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useEffect } from "react";
import { errorMessage, isUnauthenticated } from "../lib/errors.ts";
import { useCurrentUser } from "../lib/session.ts";

/**
 * Shows children to a signed-in user. People who are not signed in (or
 * whose session ended) go to sign-in, then back to where they were, if that
 * is under area, such as "/console".
 */
export function SignedIn({
  area,
  children,
}: {
  area: string;
  children: (
    me: GetCurrentUserResponse & { user: NonNullable<GetCurrentUserResponse["user"]> },
  ) => ReactNode;
}) {
  const { data, error, isPending } = useCurrentUser();
  const navigate = useNavigate();
  const signedOut = isUnauthenticated(error);

  // Runs once per change; a <Navigate> element would run on every render
  // and loop while the location changes.
  useEffect(() => {
    if (!signedOut) return;
    const here = window.location.pathname + window.location.search;
    // Signing out leaves the area for sign-in, and the last check of the
    // user can end after that: then there is nothing to come back to.
    if (!here.startsWith(area)) return;
    void navigate({ to: "/sign-in", search: { redirect: here }, replace: true });
  }, [signedOut, navigate, area]);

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
  return children({ ...data, user: data.user });
}
