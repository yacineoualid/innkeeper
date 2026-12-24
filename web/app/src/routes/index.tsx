// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, redirect } from "@tanstack/react-router";

/**
 * The panel's own address leads to the console, which asks for a sign-in
 * first. An installation that sells hosting will have its shop here.
 */
export const Route = createFileRoute("/")({
  beforeLoad: () => {
    throw redirect({ to: "/console" });
  },
});
