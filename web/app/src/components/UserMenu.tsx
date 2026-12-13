// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AuthService, type User } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { CircleUserRound, LogOut } from "lucide-react";
import { useState } from "react";

/** The signed-in user's name and a sign-out button. */
export function UserMenu({ user }: { user: User }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);

  async function signOut() {
    setBusy(true);
    try {
      await createClient(AuthService, transport).signOut({});
    } finally {
      // Forget everything cached for this user, even if the call failed.
      queryClient.removeQueries();
      setBusy(false);
      await navigate({ to: "/sign-in" });
    }
  }

  // Below md both controls show only an icon; their text stays in the
  // accessible name, so screen readers announce the same at every width.
  return (
    <div className="flex items-center gap-2 md:gap-3">
      <Link
        to="/console/account"
        title="Your account"
        className="flex rounded-md p-1.5 text-fg-muted hover:bg-canvas hover:text-fg md:block md:px-1 md:py-0 md:text-right md:text-sm md:leading-tight md:text-fg"
      >
        <CircleUserRound aria-hidden size={20} className="md:hidden" />
        <span className="sr-only md:not-sr-only md:block">
          <span className="block max-w-60 truncate font-medium">{user.name}</span>{" "}
          <span className="block max-w-60 truncate text-xs text-fg-muted">{user.email}</span>
        </span>
      </Link>
      <button
        type="button"
        onClick={signOut}
        disabled={busy}
        title="Sign out"
        className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-md border border-line p-2 text-sm font-medium text-fg-muted hover:bg-canvas hover:text-fg focus-visible:outline-2 focus-visible:outline-focus disabled:opacity-60 md:px-2.5 md:py-1.5"
      >
        <LogOut aria-hidden size={16} />
        <span className="sr-only md:not-sr-only">Sign out</span>
      </button>
    </div>
  );
}
