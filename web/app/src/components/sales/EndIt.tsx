// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  EndingRule,
  EndingService,
  Period,
  type ReadEndingResponse,
  type Subscription,
} from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

/** Several of one product are told apart by their projects. */
export const nameOf = (s: Subscription) =>
  s.projectName ? `${s.productName} (${s.projectName})` : s.productName;

/** Whether something goes on by itself, so that somebody can end it. */
export const goesOn = (s: Subscription) =>
  !s.endedAt && s.price !== undefined && s.price.period !== Period.ONCE;

/** What follows on the last day of something, in sentences. */
export function EndingSentences({
  ending: e,
  whose,
}: {
  ending: ReadEndingResponse;
  whose: "yours" | "theirs";
}) {
  const [has, sits, were] =
    whose === "yours" ? ["You have it", "you", "You were"] : ["They have it", "they", "They were"];
  return (
    <>
      <p>
        {has} until <strong>{e.endsOn && formatDate(e.endsOn)}</strong>.{" "}
        {e.rule === EndingRule.NOTICE
          ? `That is a month from today: after the first period, ${sits} can leave at any time.`
          : "That is the end of the period that goes on."}
      </p>
      {e.projectName && (
        <p>
          After that, the project <strong>{e.projectName}</strong> is suspended: its sites and
          programs stop, and nobody can sign in to it or to its mailboxes.
          {whose === "yours" && " Save what you want to keep before that."}
        </p>
      )}
      {e.domainName && (
        <p>
          The domain <strong>{e.domainName}</strong> stays registered
          {e.domainUntil && ` until ${formatDate(e.domainUntil)}`}, and is not renewed. Then the
          site and the mail stop working there, and later anybody can register it. If {sits} want to
          keep it, {sits} have to move it to another provider before that. Its code is under{" "}
          {whose === "yours" ? (
            <Link to="/panel/domains" className="underline underline-offset-4">
              Domains
            </Link>
          ) : (
            "Domains in their panel"
          )}
          .
        </p>
      )}
      {e.extras.length > 0 && <p>These end with it: {e.extras.join(", ")}.</p>}
      {e.comesBack && (
        <p>
          {were} billed {moneyText(e.comesBack)} for the time after that day. A credit note takes
          that back.
        </p>
      )}
    </>
  );
}

/** Ends something that a customer has, or takes that back (ADR-0048, decision 13). */
export function EndIt({
  customerId,
  subscription: s,
}: {
  customerId: string;
  subscription: Subscription;
}) {
  const client = createClient(EndingService, useTransport());
  const queries = useQueryClient();
  const [asks, setAsks] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const ending = useQuery(
    EndingService.method.readEnding,
    { customerId, subscriptionId: s.id },
    { enabled: asks },
  );
  if (!goesOn(s)) return null;
  const name = nameOf(s);
  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      setAsks(false);
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const request = { customerId, subscriptionId: s.id };
  if (s.endsOn) {
    if (s.endsWith) return null;
    return (
      <div className="flex flex-col gap-2">
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button
            busy={busy}
            aria-label={`${s.becomes ? "Do not change it" : "Let it go on"}: ${name}`}
            onClick={() => void run(() => client.takeBackEnding(request))}
          >
            {s.becomes ? "Do not change it" : "Let it go on"}
          </Button>
        </div>
      </div>
    );
  }
  if (!asks) {
    return (
      <div>
        <Button onClick={() => setAsks(true)} aria-label={`End… ${name}`}>
          End…
        </Button>
      </div>
    );
  }
  const problem = error ?? (ending.error && errorMessage(ending.error));
  return (
    <section
      aria-label={`End ${name}`}
      className="flex w-full flex-col gap-3 rounded-md border border-line p-3 text-sm"
    >
      {ending.isPending && <p className="text-fg-muted">Loading…</p>}
      {ending.data && <EndingSentences ending={ending.data} whose="yours" />}
      {ending.data && <p>Until then, you can take it back here.</p>}
      {problem && <Notice tone="danger">{problem}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="danger"
          busy={busy}
          disabled={!ending.data}
          onClick={() => void run(() => client.planEnding(request))}
        >
          {ending.data?.endsOn ? `End it on ${formatDate(ending.data.endsOn)}` : "End it"}
        </Button>
        <Button onClick={() => setAsks(false)} disabled={busy}>
          Keep it
        </Button>
      </div>
    </section>
  );
}
