// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AuthService, type User } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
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
    <div className="flex items-center gap-3">
      <span className="hidden text-right text-sm leading-tight sm:block">
        <span className="block font-medium">{user.name}</span>
        <span className="block text-xs text-fg-muted">{user.email}</span>
      </span>
      <button
        type="button"
        onClick={signOut}
        disabled={busy}
        className="inline-flex items-center gap-1.5 rounded-md border border-line px-2.5 py-1.5 text-sm font-medium text-fg-muted hover:bg-canvas hover:text-fg focus-visible:outline-2 focus-visible:outline-focus disabled:opacity-60"
      >
        <LogOut aria-hidden size={16} />
        Sign out
      </button>
    </div>
  );
}
