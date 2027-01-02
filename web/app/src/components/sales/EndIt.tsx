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
import { Button, cx, Notice, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { howMany } from "../../lib/resellers.ts";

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
      {e.reseller && (
        <p>
          After that, {sits} are no reseller any more.
          {e.resellerCustomers > 0 &&
            (whose === "yours"
              ? ` What your ${howMany(e.resellerCustomers, "customer", "customers")} have goes on for now, and you can change nothing there. Tell your host who is to look after them.`
              : ` They have ${howMany(e.resellerCustomers, "customer", "customers")}. What these have goes on, and the reseller can change nothing there. Then say who looks after them: you, or another reseller.`)}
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
  onKeep,
}: {
  customerId: string;
  subscription: Subscription;
  /** It is asked at once, as a part of something that this closes. Otherwise a button asks for it. */
  onKeep?: () => void;
}) {
  const client = createClient(EndingService, useTransport());
  const queries = useQueryClient();
  const [pressed, setAsks] = useState(false);
  const asks = pressed || !!onKeep;
  const [ended, setEnded] = useState(false);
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
        {ended && <Why request={request} name={name} />}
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
      className={cx(
        "flex w-full flex-col gap-3 text-sm",
        !onKeep && "rounded-md border border-line p-3",
      )}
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
          onClick={() =>
            void run(async () => {
              await client.planEnding(request);
              setEnded(true);
            })
          }
        >
          {ending.data?.endsOn ? `End it on ${formatDate(ending.data.endsOn)}` : "End it"}
        </Button>
        <Button onClick={() => (onKeep ? onKeep() : setAsks(false))} disabled={busy}>
          Keep it
        </Button>
      </div>
    </section>
  );
}

/** Asks why, after it is done, so that nobody has to answer in order to leave (ADR-0058). */
function Why({
  request,
  name,
}: {
  request: { customerId: string; subscriptionId: string };
  name: string;
}) {
  const client = createClient(EndingService, useTransport());
  const [words, setWords] = useState("");
  const [state, setState] = useState<"asks" | "busy" | "said">("asks");
  const [error, setError] = useState<string>();
  if (state === "said") {
    return (
      <p role="status" className="text-sm">
        Thank you. Your host can read it now.
      </p>
    );
  }
  return (
    <form
      aria-label={`Why you end ${name}`}
      className="flex flex-col gap-3 rounded-md border border-line p-3"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!words.trim()) return setError("Write something first, or leave it.");
        setState("busy");
        setError(undefined);
        try {
          await client.sayWhyItEnds({ ...request, words });
          setState("said");
        } catch (e) {
          setError(errorMessage(e));
          setState("asks");
        }
      }}
    >
      <TextArea
        label="What was missing, or what went wrong?"
        hint="It ends in any case. You do not have to answer this."
        rows={3}
        maxLength={1000}
        value={words}
        onChange={(e) => setWords(e.target.value)}
        error={error}
      />
      <div>
        <Button type="submit" busy={state === "busy"}>
          Tell your host
        </Button>
      </div>
    </form>
  );
}
