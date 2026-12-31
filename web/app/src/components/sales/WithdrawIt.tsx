// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListRightsResponse,
  type Subscription,
  type WaitingWithdrawal,
  WithdrawalService,
} from "@innkeeper/api";
import { Button, cx, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { nameOf } from "./EndIt.tsx";

/** From what a customer can withdraw. */
export function useRights(customerId: string, enabled: boolean): ListRightsResponse | undefined {
  return useQuery(WithdrawalService.method.listRights, { customerId }, { enabled }).data;
}

function useRun() {
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, run };
}

/** Withdraws from something, as long as the law lets consumers do so (ADR-0051, decision 29). */
export function WithdrawIt({
  customerId,
  subscription: s,
  rights,
  whose = "yours",
  onKeep,
}: {
  customerId: string;
  subscription: Subscription;
  rights?: ListRightsResponse;
  /** It is asked at once, as a part of something that this closes. Otherwise a button asks for it. */
  onKeep?: () => void;
  /** Theirs for the staff, who do it if somebody wrote or called. */
  whose?: "yours" | "theirs";
}) {
  const client = createClient(WithdrawalService, useTransport());
  const [pressed, setAsks] = useState(false);
  const asks = pressed || !!onKeep;
  const { busy, error, run } = useRun();
  const right = rights?.rights.find((r) => r.subscriptionId === s.id);
  if (!right) return null;
  const name = nameOf(s);
  const [they, They, their] =
    whose === "yours" ? ["you", "You", "your"] : ["they", "They", "their"];
  if (!asks) {
    return (
      <div>
        <Button onClick={() => setAsks(true)} aria-label={`Withdraw… ${name}`}>
          Withdraw…
        </Button>
      </div>
    );
  }
  return (
    <section
      aria-label={`Withdraw from ${name}`}
      className={cx(
        "flex w-full flex-col gap-3 text-sm",
        !onKeep && "rounded-md border border-line p-3",
      )}
    >
      <p>
        {right.renewal
          ? `As it was renewed, ${they} can withdraw from it`
          : `${They} can withdraw from ${their} order`}{" "}
        until <strong>{right.until && formatDate(right.until)}</strong>, without a reason. Then it
        is over at once.
      </p>
      {right.projectName && (
        <p>
          The project <strong>{right.projectName}</strong> is suspended at once: its sites and
          programs stop, and nobody can sign in to it or to its mailboxes.
          {whose === "yours" && " Save what you want to keep before that."}
        </p>
      )}
      {right.keepsDomain && (
        <p>
          The domain <strong>{right.keepsDomain}</strong> goes on: it is a contract of its own, from
          which {they} can withdraw as well.
        </p>
      )}
      {right.domainName && (
        <p>
          {right.domainStays ? (
            <>
              The domain <strong>{right.domainName}</strong> stays {whose}: {they} had it before. If
              it is here, it stays registered to its end, and is not renewed. Until then, {they} can
              move it on to another provider. The code for that is under{" "}
              {whose === "yours" ? (
                <Link to="/panel/domains" className="underline underline-offset-4">
                  Domains
                </Link>
              ) : (
                "Domains in their panel"
              )}
              .
            </>
          ) : right.domainTaken ? (
            <>
              {They} have the code to move the domain <strong>{right.domainName}</strong>. It stays
              registered until {they} have done that, and is not renewed.
            </>
          ) : (
            <>
              The domain <strong>{right.domainName}</strong> goes back to its registry a day later.
              Then the site and the mail stop working there, and anybody can register it. If {they}{" "}
              want to keep it, {they} have to get the code within that day with which it moves to
              another provider. It is under{" "}
              {whose === "yours" ? (
                <Link to="/panel/domains" className="underline underline-offset-4">
                  Domains
                </Link>
              ) : (
                "Domains in their panel"
              )}
              .
            </>
          )}
        </p>
      )}
      <p>
        {right.back ? (
          <>
            {They} get <strong>{moneyText(right.back)}</strong> back.
          </>
        ) : (
          `${They} paid nothing yet, so nothing comes back.`
        )}
        {right.kept &&
          (right.keptForBack
            ? ` ${moneyText(right.kept)} is for getting the domain back, and for the days until today.`
            : ` ${moneyText(right.kept)} is for the days until today, on which ${they} had it.`)}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="danger"
          busy={busy}
          onClick={() => void run(() => client.withdrawFrom({ customerId, subscriptionId: s.id }))}
        >
          Confirm withdrawal
        </Button>
        <Button onClick={() => (onKeep ? onKeep() : setAsks(false))} disabled={busy}>
          Keep it
        </Button>
      </div>
    </section>
  );
}

/** What somebody withdrew from without signing in, until it is carried out (decision 31). */
export function Waiting({
  customerId,
  rights,
  whose = "yours",
}: {
  customerId: string;
  rights?: ListRightsResponse;
  whose?: "yours" | "theirs";
}) {
  return rights?.waiting.map((w) => (
    <One key={w.id} customerId={customerId} withdrawal={w} whose={whose} />
  ));
}

function One({
  customerId,
  withdrawal: w,
  whose,
}: {
  customerId: string;
  withdrawal: WaitingWithdrawal;
  whose: "yours" | "theirs";
}) {
  const client = createClient(WithdrawalService, useTransport());
  const { busy, error, run } = useRun();
  return (
    <Notice tone="warning" title={`Somebody withdrew from ${w.what}`}>
      <div className="flex flex-col gap-3">
        <p>
          It came in without a sign-in on {w.receivedAt && formatTime(w.receivedAt)}, in the name of{" "}
          {w.name}. On {w.stopsAt && formatTime(w.stopsAt)} it is carried out: then it is over, and
          the money goes back.
        </p>
        {error && <p role="alert">{error}</p>}
        <div>
          <Button
            busy={busy}
            onClick={() => void run(() => client.refuseWithdrawal({ customerId, id: w.id }))}
          >
            {whose === "yours" ? "That was not us" : "It was not them"}: let it go on
          </Button>
        </div>
      </div>
    </Notice>
  );
}
