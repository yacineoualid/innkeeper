// SPDX-License-Identifier: AGPL-3.0-only

import { createQueryOptions, useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, AccountState, HostingService, PlaceService } from "@innkeeper/api";
import { useQueries } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import { refreshInterval } from "./hosting.ts";
import { customersWith, isStaff, Permission, useCurrentUser } from "./session.ts";

const key = "innkeeper.project";
const watching = new Set<() => void>();
const kept = () => sessionStorage.getItem(key) ?? "";

/** Keeps at which project somebody looks, for this tab, so that their bills do not take it away. */
export function keepProject(id: string) {
  if (kept() === id) return;
  sessionStorage.setItem(key, id);
  for (const tell of watching) tell();
}

const goes = (a: Account) =>
  a.state === AccountState.REMOVING || a.state === AccountState.LAST_BACKUP;

/** The one project of somebody, if they have only one, and it is there to stay. */
export function onlyProject(all: Account[] | undefined): Account | undefined {
  const [only, ...others] = all ?? [];
  return only && others.length === 0 && !goes(only) ? only : undefined;
}

/**
 * The projects of a customer's people, and the one at which they look: that of the address, or the last
 * one, or the only one. The staff have the menu of the console, and look at any.
 */
export function useOwnProjects(inAddress?: string) {
  const me = useCurrentUser().data;
  const enabled = !!me && !isStaff(me);
  const { data, error } = useQuery(
    HostingService.method.listAccounts,
    {},
    { enabled, refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const last = useSyncExternalStore((tell) => {
    watching.add(tell);
    return () => watching.delete(tell);
  }, kept);
  const all = enabled ? (data?.accounts ?? []) : [];
  const reads = enabled && !data && !error;
  const by = (id: string | undefined) => all.find((a) => a.id === id);
  const here = by(inAddress) ?? (inAddress ? undefined : (by(last) ?? onlyProject(all)));
  return {
    all: [...all].sort((a, b) => a.name.localeCompare(b.name)),
    here,
    /** Its ID, also before anything of it is known. */
    id: here?.id ?? (reads ? inAddress || last || undefined : undefined),
    /** Nobody knows yet whether there is one. */
    reads,
  };
}

/** Whether somebody has a place in which they could make another project. */
export function useFreePlace(): boolean {
  const me = useCurrentUser().data;
  const transport = useTransport();
  const customers =
    me && !isStaff(me) && !me.look ? customersWith(me, Permission.ProjectsMake) : [];
  const all = useQueries({
    queries: customers.map((c) =>
      createQueryOptions(
        PlaceService.method.listPlaces,
        { customerId: c.customerId },
        { transport },
      ),
    ),
  });
  return all.some((q) => q.data?.places.some((p) => p.taken < p.places));
}
