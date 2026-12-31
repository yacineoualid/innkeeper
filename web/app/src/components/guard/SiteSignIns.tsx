// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { GuardService } from "@innkeeper/api";
import { cx, Notice, Switch } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";

/** Whether the edge slows down failed sign-ins to a site's WordPress (ADR-0029, decision 17). */
export function SiteSignIns({
  siteId,
  name,
  canManage,
}: {
  siteId: string;
  /** Which site it is, where it is one of several. */
  name?: string;
  canManage: boolean;
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const { data } = useQuery(GuardService.method.getSiteSignIns, { siteId }, { retry: false });
  const [asked, setAsked] = useState<boolean>();
  const [error, setError] = useState<string>();
  if (!data?.applies) return null;

  async function limit(limited: boolean) {
    setError(undefined);
    setAsked(limited);
    try {
      await createClient(GuardService, transport).setSiteSignIns({ siteId, limited });
      await queryClient.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setAsked(undefined);
    }
  }
  const label = name
    ? `Slow down wrong passwords in ${name}`
    : "Slow down failed sign-ins to WordPress";
  return (
    <div className={cx("flex flex-col gap-2", !name && "border-line border-t pt-4")}>
      {canManage ? (
        <Switch
          label={label}
          hint={
            name
              ? "After ten in five minutes, an address has to wait"
              : "After ten wrong passwords within five minutes, an address has to wait. Turn it off if all visitors come through one address, such as a proxy's."
          }
          checked={asked ?? data.limited}
          disabled={asked !== undefined}
          onChange={(on) => void limit(on)}
        />
      ) : (
        <p className="font-medium">
          {label}: {data.limited ? "on" : "off"}
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
