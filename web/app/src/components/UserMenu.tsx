// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { AuthService, type User } from "@innkeeper/api";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { ChevronDown, LogOut, UserRound } from "lucide-react";
import { forgetOpened } from "../lib/forget.ts";

/** Up to two initials, such as "AM" for "Alex Martin". */
export function initials(name: string, email: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  const first = words[0]?.[0] ?? email[0] ?? "?";
  const last = words.length > 1 ? (words.at(-1)?.[0] ?? "") : "";
  return (first + last).toUpperCase();
}

/**
 * The signed-in user's menu: their name, Your account and Sign out. On a
 * phone only the initials show.
 */
export function UserMenu({
  user,
  accountPage,
}: {
  user: User;
  /** Your account, in the area where they are. */
  accountPage: "/console/account" | "/panel/account";
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  async function signOut() {
    try {
      await createClient(AuthService, transport).signOut({});
    } finally {
      // Forget everything cached for this user, even if the call failed.
      queryClient.removeQueries();
      forgetOpened();
      await navigate({ to: "/sign-in" });
    }
  }

  return (
    <Menu
      align="end"
      trigger={
        <button
          type="button"
          className="flex items-center gap-2 rounded-full p-0.5 text-sm font-medium hover:bg-canvas focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus sm:pe-2"
        >
          <span
            aria-hidden
            className="grid size-8 place-items-center rounded-full bg-fg text-xs font-semibold text-canvas"
          >
            {initials(user.name, user.email)}
          </span>
          <span className="sr-only">Account: </span>
          <span className="sr-only sm:not-sr-only">{user.name}</span>
          <ChevronDown aria-hidden size={14} className="hidden text-fg-muted sm:block" />
        </button>
      }
    >
      <MenuLabel>
        <span className="block text-sm text-fg">{user.name}</span>
        {user.email}
      </MenuLabel>
      <MenuSeparator />
      <MenuItem icon={<UserRound size={16} />} onSelect={() => navigate({ to: accountPage })}>
        Your account
      </MenuItem>
      <MenuItem icon={<LogOut size={16} />} onSelect={signOut}>
        Sign out
      </MenuItem>
    </Menu>
  );
}
