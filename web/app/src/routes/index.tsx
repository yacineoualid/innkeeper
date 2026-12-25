// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { GoHome } from "../components/Home.tsx";
import { SignedIn } from "../components/SignedIn.tsx";

/**
 * The panel's own address leads staff to the console and customers to their
 * projects, once they have signed in. An installation that sells hosting will
 * have its shop here.
 */
export const Route = createFileRoute("/")({
  component: () => <SignedIn area="/">{(me) => <GoHome me={me} />}</SignedIn>,
});
