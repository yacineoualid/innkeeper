// SPDX-License-Identifier: AGPL-3.0-only

import { createConnectQueryKey } from "@connectrpc/connect-query";
import { DeskService } from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";

/**
 * Reads the list of tickets again, and how many wait. It stands beside the open ticket, so what becomes of that one
 * has to show there at once.
 */
export function useListAgain(): () => Promise<unknown> {
  const queries = useQueryClient();
  return () =>
    Promise.all([
      queries.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: DeskService.method.listTickets,
          cardinality: "finite",
        }),
      }),
      queries.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: DeskService.method.countTickets,
          cardinality: "finite",
        }),
      }),
    ]);
}
