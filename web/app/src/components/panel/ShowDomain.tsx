// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type DomainProof, SiteService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { CopyField } from "./CopyField.tsx";

/** The record that shows whose a domain is, to copy (ADR-0052). */
export function ProofRecord({ proof }: { proof: DomainProof }) {
  return (
    <div className="flex max-w-xl flex-col gap-2">
      <CopyField
        label="Name of the TXT record"
        caption="A TXT record, name"
        value={proof.recordName}
      />
      <CopyField label="Value of the TXT record" caption="Value" value={proof.recordValue} />
    </div>
  );
}

/**
 * Nothing is served under a domain that led here before somebody entered it, until they show
 * that it is theirs. The staff can say so, too.
 */
export function ShowDomain({
  proof,
  projectId,
  what,
  canManage,
  onChange,
}: {
  proof: DomainProof;
  projectId: string;
  /** What waits for it, such as "The site is not there yet". */
  what: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const staff = can(useCurrentUser().data, Permission.ProjectsManage);
  const sites = createClient(SiteService, useTransport());
  const [busy, setBusy] = useState<"look" | "confirm">();
  const [error, setError] = useState<string>();
  const [missing, setMissing] = useState(false);
  const { domain } = proof;

  async function run(which: "look" | "confirm", work: () => Promise<boolean>) {
    setBusy(which);
    setError(undefined);
    setMissing(false);
    try {
      setMissing(!(await work()));
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Notice tone="warning" title={`Show that ${domain} is yours`}>
      <div className="flex flex-col gap-3">
        <p>
          {domain} led to this server already before it was entered here. {what}: somebody else
          could have entered it. Add this record where the DNS of the domain is. It can go again
          once we have seen it.
        </p>
        <ProofRecord proof={proof} />
        <p className="text-xs">
          We look for it every now and then{" "}
          {proof.lookedAt && `, the last time on ${formatTime(proof.lookedAt)}`}.
        </p>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button
              busy={busy === "look"}
              disabled={busy !== undefined}
              aria-label={`Look now for the record of ${domain}`}
              onClick={() =>
                void run(
                  "look",
                  async () => (await sites.lookAtDomain({ projectId, domain })).proven,
                )
              }
            >
              Look now
            </Button>
            {staff && (
              <Button
                busy={busy === "confirm"}
                disabled={busy !== undefined}
                onClick={() =>
                  void run("confirm", async () => {
                    await sites.confirmDomain({ projectId, domain });
                    return true;
                  })
                }
              >
                I know that it is theirs
              </Button>
            )}
          </div>
        )}
        {missing && (
          <p>
            The record is not there yet. After you have entered it, it takes some minutes with most
            providers.
          </p>
        )}
        {error && <p className="text-danger-fg">{error}</p>}
      </div>
    </Notice>
  );
}
