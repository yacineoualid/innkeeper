// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Check, SetupService } from "@innkeeper/api";
import { Badge, Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeCheck } from "../../lib/setup.ts";

/** Runs the email health checks and shows their results. */
export function EmailChecks() {
  const transport = useTransport();
  const [checks, setChecks] = useState<Check[]>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function run() {
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(SetupService, transport).checkEmail({});
      setChecks(res.checks);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <div>
        <Button busy={busy} onClick={run}>
          {checks ? "Check again" : "Run the checks"}
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {checks && (
        <ul className="flex flex-col gap-3" aria-label="Email health checks">
          {checks.map((c) => {
            const d = describeCheck(c.result);
            return (
              <li key={c.id} className="flex flex-col gap-1 rounded-md border border-line p-3">
                <div className="flex items-start gap-2">
                  <Badge tone={d.tone}>{d.label}</Badge>
                  <p className="text-sm">{c.message}</p>
                </div>
                {c.fix && <p className="text-sm text-fg-muted">{c.fix}</p>}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
