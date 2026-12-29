// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BringService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";

/** Whether customers bring their sites here themselves, or the host does it (ADR-0066). */
export function BringSites({ canManage }: { canManage: boolean }) {
  const enabled = useInstallation().data?.features.includes(Feature.Customers) ?? false;
  const { data, error, refetch } = useQuery(BringService.method.readBringSettings, {}, { enabled });
  const client = createClient(BringService, useTransport());
  const [busy, setBusy] = useState(false);
  const [wrong, setWrong] = useState<string>();
  if (!enabled) return null;

  async function set(customers: boolean) {
    setBusy(true);
    setWrong(undefined);
    try {
      await client.setBringSettings({ customers });
      await refetch();
    } catch (e) {
      setWrong(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="Customers bring their sites">
      <div className="flex flex-col items-start gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && (
          <>
            <p>
              {data.customers
                ? "They can: whoever has an empty project uploads the backup of their cPanel account, and it fills the project. You see it under Moves. It takes no more than the project may have, and nobody waits for you."
                : "They cannot. They read that they should ask you, and you bring their accounts here under Moves."}
            </p>
            {canManage && (
              <Button busy={busy} onClick={() => void set(!data.customers)}>
                {data.customers ? "Do it for them instead" : "Let them do it"}
              </Button>
            )}
          </>
        )}
        {wrong && <Notice tone="danger">{wrong}</Notice>}
      </div>
    </Card>
  );
}
