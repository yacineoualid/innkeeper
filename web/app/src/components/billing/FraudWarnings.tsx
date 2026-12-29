// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FraudDecision, FraudService, type FraudWarning } from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

/**
 * Banks that say that somebody else paid (ADR-0052): what waits for a decision, and what was
 * decided lately. On a customer's page, only what is about them and waits.
 */
export function FraudWarnings({
  customerId = "",
  canManage,
}: {
  customerId?: string;
  canManage: boolean;
}) {
  const { data, error } = useQuery(FraudService.method.listFraudWarnings, { customerId });
  const client = useQueryClient();
  const [done, setDone] = useState("");
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  const waits = new Map<string, FraudWarning[]>();
  const decided: FraudWarning[] = [];
  for (const w of data?.warnings ?? []) {
    if (w.decision !== FraudDecision.UNSPECIFIED) decided.push(w);
    else waits.set(w.customerId, [...(waits.get(w.customerId) ?? []), w]);
  }
  const past = customerId ? [] : decided;
  if (waits.size === 0 && past.length === 0 && !done) return null;
  return (
    <Card
      title="Warnings of banks"
      description="A bank says that the owner of a card did not pay. If all of the money goes back now, the bank does not take it, and there is no fee for that."
    >
      <div className="flex flex-col gap-4">
        {done && <Notice tone="success">{done}</Notice>}
        {waits.size > 0 && (
          <ul aria-label="Warnings that wait for you" className="divide-y divide-line">
            {[...waits].map(([id, warnings]) => (
              <Waiting
                key={id}
                customerId={id}
                warnings={warnings}
                canManage={canManage}
                onDone={async (text) => {
                  setDone(text);
                  // Their projects, products and bills are others now.
                  await client.invalidateQueries();
                }}
              />
            ))}
          </ul>
        )}
        {past.length > 0 && (
          <details className="text-sm">
            <summary className="cursor-pointer">
              Decided in the last 90 days ({past.length})
            </summary>
            <ul className="mt-2 flex flex-col gap-2">
              {past.map((w) => (
                <li key={w.paymentId} className="break-words">
                  {w.decidedAt && `${formatDate(w.decidedAt)}: `}
                  {w.customerName || "Somebody who is gone"}, {w.amount && moneyText(w.amount)}.{" "}
                  {w.decision === FraudDecision.GAVE_BACK
                    ? "The money went back, and all of theirs ended."
                    : "All was well."}
                  {w.decidedBy && ` By ${w.decidedBy}.`}
                </li>
              ))}
            </ul>
          </details>
        )}
      </div>
    </Card>
  );
}

/** The same on a customer's page, for whoever may see bills. */
export function CustomerWarnings({ customerId }: { customerId: string }) {
  const { can } = useSide();
  const sells = useInstallation().data?.features.includes(Feature.Commerce);
  if (!sells || !can(Permission.SalesRead)) return null;
  return <FraudWarnings customerId={customerId} canManage={can(Permission.SalesManage)} />;
}

function Waiting({
  customerId,
  warnings,
  canManage,
  onDone,
}: {
  customerId: string;
  warnings: FraudWarning[];
  canManage: boolean;
  onDone: (text: string) => Promise<unknown>;
}) {
  const fraud = createClient(FraudService, useTransport());
  const [ending, setEnding] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const name = warnings[0]?.customerName ?? "";
  const stopped = warnings.some((w) => w.stopped);

  async function run(work: () => Promise<string>) {
    setBusy(true);
    setError(undefined);
    try {
      await onDone(await work());
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  const letGoOn = () =>
    run(async () => {
      await fraud.letWarnedGoOn({ customerId });
      return stopped ? `${name} goes on as before, and has an email about it.` : "Noted.";
    });
  const end = () =>
    run(async () => {
      const { givesBack, later } = await fraud.endWarned({ customerId });
      if (!givesBack) return `All that ${name} had has ended.`;
      return `All that ${name} had has ended. ${moneyText(givesBack)} ${later ? "go back as soon as the payment service answers" : "are on their way back"}.`;
    });

  return (
    <li className="flex flex-col gap-3 py-4 first:pt-0 last:pb-0">
      <p className="flex flex-wrap items-center gap-2 text-base font-medium">
        <Link
          to="/console/customers/$customerId"
          params={{ customerId }}
          className="break-words underline underline-offset-4"
        >
          {name}
        </Link>
        {stopped && <Badge tone="danger">Suspended</Badge>}
      </p>
      <ul className="flex flex-col gap-1 text-sm">
        {warnings.map((w) => (
          <li key={w.paymentId} className="break-words">
            {w.amount && moneyText(w.amount)} for{" "}
            <Link
              to="/console/bills/$customerId/$invoiceId"
              params={{ customerId, invoiceId: w.invoiceId }}
              className="underline underline-offset-4"
            >
              {w.invoiceNumber}
            </Link>
            {w.heardAt && `, ${formatTime(w.heardAt)}`}: {sentence(w.reason.replaceAll("_", " "))}
            {w.taken && " The bank has taken the money back already."}
          </li>
        ))}
      </ul>
      <p className="text-sm text-fg-muted">
        {stopped
          ? "They are new, so Innkeeper has suspended all of their projects, and has written to them. Whoever is wrongly suspended writes back soon."
          : "You know them, so nothing was suspended. Ask them: often, somebody of the family paid, or did not know the name on the statement. If they did not pay, give the money back on their page."}
      </p>
      {canManage && !ending && (
        <div className="flex flex-wrap gap-3">
          {stopped && (
            <Button disabled={busy} onClick={() => setEnding(true)}>
              Give the money back, and end it…
            </Button>
          )}
          <Button busy={busy} onClick={() => void letGoOn()}>
            {stopped ? "Let them go on" : "All is well"}
          </Button>
        </div>
      )}
      {ending && (
        <div className="flex flex-col gap-3 rounded-md border border-line p-3">
          <p className="text-sm">
            All that {name} paid online goes back to where it came from. Their bills are taken back,
            and all that they have ends today. Their projects stay suspended, until you remove them.
          </p>
          <div className="flex flex-wrap gap-3">
            <Button variant="danger" busy={busy} onClick={() => void end()}>
              Give it back, and end all of it
            </Button>
            <Button disabled={busy} onClick={() => setEnding(false)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}
