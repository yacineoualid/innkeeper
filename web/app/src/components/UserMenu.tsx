// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AuthService, type User } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { LogOut } from "lucide-react";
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

  return (
    <div className="flex min-w-0 items-center gap-3">
      {/* Long names and addresses are cut short rather than widen the header. */}
      <Link
        to="/console/account"
        title="Your account"
        className="hidden min-w-0 rounded-md px-1 text-right text-sm leading-tight hover:bg-canvas sm:block"
      >
        <span className="block truncate font-medium">{user.name}</span>
        <span className="block truncate text-xs text-fg-muted">{user.email}</span>
      </Link>
      {/* An icon on phones; the label keeps the same name at every width. */}
      <button
        type="button"
        onClick={signOut}
        disabled={busy}
        aria-label="Sign out"
        className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-line p-2 text-sm font-medium text-fg-muted hover:bg-canvas hover:text-fg focus-visible:outline-2 focus-visible:outline-focus disabled:opacity-60 sm:px-2.5 sm:py-1.5"
      >
        <LogOut aria-hidden size={16} />
        <span className="hidden sm:inline">Sign out</span>
      </button>
    </div>
  );
}
