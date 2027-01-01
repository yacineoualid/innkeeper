// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  DomainKey,
  DomainNotice,
  DomainRenewal,
  MoveNeeds,
  type SoldDomain,
  SoldDomainService,
  SoldDomainState,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, Rule, Rules, Switch, type Tone } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { registrarInfo } from "../../lib/registrars.ts";

/** How many are shown at once: with more, somebody looks for one. */
const SHOWN = 50;
/** How often the list is read again while one is on its way. */
const AGAIN = 5000;

const underway = (d: SoldDomain) =>
  d.state === SoldDomainState.ORDERED || d.state === SoldDomainState.ASKED;
const over = (d: SoldDomain) =>
  d.state === SoldDomainState.LOST || d.state === SoldDomainState.ENDED;

/** The domains that customers have or ordered, for the staff (ADR-0053). */
export function SoldDomains({ canManage }: { canManage: boolean }) {
  // Until when the list is read again, as one was just asked to be renewed.
  const [soon, setSoon] = useState(0);
  const { data, error, refetch } = useQuery(
    SoldDomainService.method.listSoldDomains,
    {},
    {
      refetchInterval: (q) =>
        q.state.data?.domains.some(underway) || Date.now() < soon ? AGAIN : false,
    },
  );
  const [text, setText] = useState("");
  const [all, setAll] = useState(false);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.domains.length === 0) return null;
  const look = text.trim().toLowerCase();
  const fits = data.domains.filter(
    (d) => !look || d.name.includes(look) || d.customerName.toLowerCase().includes(look),
  );
  const waiting = fits.filter((d) => underway(d) || d.stuck);
  const out = fits.filter((d) => d.state === SoldDomainState.OUT && !d.stuck);
  const there = fits.filter((d) => d.state === SoldDomainState.ACTIVE && !d.stuck);
  const gone = fits.filter((d) => !d.stuck && over(d));
  const shown = all ? there : there.slice(0, SHOWN);
  const list = (label: string, domains: SoldDomain[]) => (
    <ul aria-label={label} className="divide-y divide-line">
      {domains.map((d) => (
        <Item
          key={d.id}
          domain={d}
          canManage={canManage}
          onChange={() => {
            setSoon(Date.now() + 30_000);
            return refetch();
          }}
        />
      ))}
    </ul>
  );
  return (
    <>
      <Card
        title="Domains of your customers"
        description="Those that they ordered here, or that you gave to them."
      >
        <div className="flex flex-col gap-6 text-sm">
          {data.domains.length > 10 && (
            <Field
              label="Find one"
              hint="By its name, or that of the customer"
              type="search"
              autoComplete="off"
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          )}
          {fits.length === 0 && <p className="text-fg-muted">Nothing fits.</p>}
          {waiting.length > 0 && (
            <section className="flex flex-col gap-2">
              <h3 className="font-medium">On their way ({waiting.length})</h3>
              {list("On their way", waiting)}
            </section>
          )}
          {out.length > 0 && (
            <section className="flex flex-col gap-2">
              <h3 className="font-medium">Ran out ({out.length})</h3>
              {list("Ran out", out)}
            </section>
          )}
          {there.length > 0 && (
            <section className="flex flex-col gap-2">
              <h3 className="font-medium">Registered ({there.length})</h3>
              {list("Registered", shown)}
              {shown.length < there.length && (
                <div>
                  <Button onClick={() => setAll(true)}>Show all {there.length}</Button>
                </div>
              )}
            </section>
          )}
          {gone.length > 0 && (
            <details>
              <summary className="cursor-pointer font-medium">Over ({gone.length})</summary>
              {list("Over", gone)}
            </details>
          )}
        </div>
      </Card>
      <Unpaid renewUnpaid={data.renewUnpaid} canManage={canManage} onChange={refetch} />
    </>
  );
}

/** What happens to domains that nobody has paid (ADR-0053, question 3). */
function Unpaid({
  renewUnpaid,
  canManage,
  onChange,
}: {
  renewUnpaid: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(SoldDomainService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(on: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      await client.saveDomainRenewal({ renewUnpaid: on });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-col gap-3">
      <Rules label="When a domain is not paid in time">
        <Rule
          name="When its bill is not paid in time"
          holds={renewUnpaid ? "It is renewed all the same" : "It is not renewed, and runs out"}
          action={
            <Switch
              label="Renew a domain also if its bill is not paid in time"
              hideLabel
              checked={renewUnpaid}
              disabled={!canManage || busy}
              onChange={(on) => void save(on)}
            />
          }
        >
          {renewUnpaid
            ? "Two days before it ends, for customers who owe you nothing else. So a forgotten transfer takes nobody's site and mail down. The bill stays open, and you pay the registrar."
            : "Its site and its mail stop then. With this on, it is renewed two days before, for customers who owe you nothing else, and you pay the registrar."}
        </Rule>
      </Rules>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

const states: Record<SoldDomainState, { tone: Tone; text: string }> = {
  [SoldDomainState.UNSPECIFIED]: { tone: "neutral", text: "" },
  [SoldDomainState.ORDERED]: { tone: "info", text: "Ordered" },
  [SoldDomainState.ASKED]: { tone: "info", text: "Being registered" },
  [SoldDomainState.ACTIVE]: { tone: "success", text: "Registered" },
  [SoldDomainState.LOST]: { tone: "neutral", text: "Could not be had" },
  [SoldDomainState.ENDED]: { tone: "neutral", text: "Ended" },
  [SoldDomainState.OUT]: { tone: "danger", text: "Ran out" },
};

type What = "retry" | "give up" | "renew" | "seen";

const notices: Record<DomainNotice, string> = {
  [DomainNotice.UNSPECIFIED]: "",
  [DomainNotice.RENEWED]: "Somebody renewed it at your registrar. Innkeeper did not do that.",
  [DomainNotice.SHORTER]: "At your registrar, it ends earlier than before.",
  [DomainNotice.RENEWS_ITSELF]:
    "Your registrar renews it by itself, whoever pays. Turn that off there.",
};

/** Of one that moves here: what its customer has to do. They got an email about it. */
const waitsFor: Record<MoveNeeds, string> = {
  [MoveNeeds.UNSPECIFIED]: "",
  [MoveNeeds.CODE]: "The code is not right, and they have to enter another one. ",
  [MoveNeeds.UNLOCK]: "It is locked at its present provider, or too young to move. ",
  [MoveNeeds.AGAIN]: "Its present provider did not let it go, and they have to try again. ",
};

/** How long before its end the staff can have a domain renewed. */
const SOON = 60 * 24 * 60 * 60 * 1000;

function Item({
  domain: d,
  canManage,
  onChange,
}: {
  domain: SoldDomain;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(SoldDomainService, useTransport());
  const [asked, setAsked] = useState(false);
  const [ends, setEnds] = useState(false);
  const [busy, setBusy] = useState<What>();
  const [error, setError] = useState<string>();
  const does: Record<What, (request: { id: string }) => Promise<unknown>> = {
    retry: client.retrySoldDomain,
    "give up": client.giveUpSoldDomain,
    renew: client.renewSoldDomain,
    seen: client.seenSoldDomain,
  };
  async function run(what: What) {
    setBusy(what);
    setError(undefined);
    try {
      await does[what]({ id: d.id });
      await onChange();
      setAsked(false);
      setEnds(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  const ranOut = d.state === SoldDomainState.OUT;
  const facts = [
    [SoldDomainState.ACTIVE, SoldDomainState.OUT].includes(d.state) && d.endsAt
      ? `${ranOut ? "ran out on" : "until"} ${formatDate(d.endsAt)}`
      : d.orderedAt && `ordered ${formatTime(d.orderedAt)}`,
    `at ${registrarInfo(d.registrar).name}${d.trial ? ", for trying out" : ""}`,
    d.projectName
      ? `DNS in the project ${d.projectName}`
      : d.nameServers.length > 0 && `DNS at ${d.nameServers.join(", ")}`,
  ].filter(Boolean);
  const state = states[d.state];
  // The host can pay for another year itself, also of one that ran out: as long as somebody has a
  // contract for it.
  const early = ranOut
    ? d.renewal !== DomainRenewal.ENDS
    : d.state === SoldDomainState.ACTIVE &&
      (d.renewal === DomainRenewal.TRUSTED || d.renewal === DomainRenewal.UNPAID) &&
      !!d.endsAt &&
      timestampMs(d.endsAt) - Date.now() < SOON;
  const renewNow = ranOut ? "Have it back now…" : "Renew it now…";
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-medium break-all">{d.name}</span>{" "}
        {d.stuck ? (
          <Badge tone="lamp">Needs you</Badge>
        ) : d.move ? (
          <Badge tone="info">
            {d.move.needs === MoveNeeds.UNSPECIFIED ? "Moves here" : "Waits for the customer"}
          </Badge>
        ) : (
          <Badge tone={state.tone}>{state.text}</Badge>
        )}{" "}
        <Link
          to="/console/customers/$customerId"
          params={{ customerId: d.customerId }}
          className="underline underline-offset-4"
        >
          {d.customerName}
        </Link>{" "}
        {!over(d) && (
          <Link
            to="/panel/domains/$customerId/$domainId"
            params={{ customerId: d.customerId, domainId: d.id }}
            aria-label={`Holder and more: ${d.name}`}
            className="underline underline-offset-4"
          >
            Holder and more
          </Link>
        )}
      </div>
      <p className="break-words text-fg-muted">{sentence(facts.join(", "))}</p>
      {d.problem && !over(d) && (
        <Notice tone={d.stuck ? "warning" : "info"}>{sentence(d.problem)}</Notice>
      )}
      {d.move && !d.stuck && (
        <p className="text-fg-muted">
          {d.move.waitsForHolder ? "Its holder has to agree by email. " : waitsFor[d.move.needs]}
          {d.move.until && `If it is not here by ${formatDate(d.move.until)}, the money goes back.`}
        </p>
      )}
      {d.proofBy && (
        <Notice tone="warning">
          The holder has to confirm {d.holderEmail || "their email address"} by{" "}
          {formatDate(d.proofBy)}, or it stops working. The registrar wrote to them.
        </Notice>
      )}
      <NextYear domain={d} />
      {d.notice !== DomainNotice.UNSPECIFIED && (
        <Notice tone="warning">
          <div className="flex flex-col items-start gap-3">
            <p>{notices[d.notice]}</p>
            {canManage && d.notice !== DomainNotice.RENEWS_ITSELF && (
              <Button
                busy={busy === "seen"}
                aria-label={`I have seen it: ${d.name}`}
                onClick={() => void run("seen")}
              >
                I have seen it
              </Button>
            )}
          </div>
        </Notice>
      )}
      {d.key === DomainKey.REFUSED && d.state === SoldDomainState.ACTIVE && (
        <p className="text-fg-muted">
          The registrar does not take the key of its DNS, so its DNS is not signed.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && (underway(d) || d.stuck || early) && !asked && !ends && (
        <div className="flex flex-wrap gap-3">
          {(underway(d) || (d.stuck && !(ranOut && early))) && (
            <Button
              busy={busy === "retry"}
              aria-label={`Go on now: ${d.name}`}
              onClick={() => void run("retry")}
            >
              Go on now
            </Button>
          )}
          {underway(d) && (
            <Button
              disabled={!!busy}
              aria-label={`Give up…: ${d.name}`}
              onClick={() => setAsked(true)}
            >
              Give up…
            </Button>
          )}
          {early && (
            <Button
              disabled={!!busy}
              aria-label={`${renewNow}: ${d.name}`}
              onClick={() => setAsked(true)}
            >
              {renewNow}
            </Button>
          )}
          {early && ranOut && (
            <Button
              disabled={!!busy}
              aria-label={`End its contract…: ${d.name}`}
              onClick={() => setEnds(true)}
            >
              End its contract…
            </Button>
          )}
        </div>
      )}
      {asked && early && (
        <div className="flex flex-col items-start gap-3">
          <p>
            {ranOut
              ? `Innkeeper gets ${d.name} back at once. You pay ${registrarInfo(d.registrar).name} for that${d.backEarly ? "" : ", and more than for a year"}, and nobody can take it back.`
              : `${d.name} is renewed for a year at once. You pay ${registrarInfo(d.registrar).name} for that, and nobody can take it back. The bill stays open.`}
          </p>
          <div className="flex flex-wrap gap-3">
            <Button variant="primary" busy={!!busy} onClick={() => void run("renew")}>
              {ranOut ? "Have" : "Renew"} {d.name}
              {ranOut && " back"}
            </Button>
            <Button disabled={!!busy} onClick={() => setAsked(false)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {ends && early && (
        <div className="flex flex-col items-start gap-3">
          <p>
            Innkeeper does not get {d.name} back. The bill for that year is taken back, with what{" "}
            {d.customerName} paid for it. They can still order the domain back in their panel.
          </p>
          <div className="flex flex-wrap gap-3">
            <Button variant="danger" busy={!!busy} onClick={() => void run("give up")}>
              End the contract of {d.name}
            </Button>
            <Button disabled={!!busy} onClick={() => setEnds(false)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {asked && underway(d) && (
        <div className="flex flex-col items-start gap-3">
          <p>
            The order of {d.name} is taken back, and the money for it goes back to {d.customerName},
            who gets an email.
          </p>
          <div className="flex flex-wrap gap-3">
            <Button variant="danger" busy={!!busy} onClick={() => void run("give up")}>
              Give up {d.name}
            </Button>
            <Button disabled={!!busy} onClick={() => setAsked(false)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
    </li>
  );
}

/** Whether a domain goes on for another year, and why not. */
function NextYear({ domain: d }: { domain: SoldDomain }) {
  const until = d.endsAt ? formatDate(d.endsAt) : "its end";
  const bill = d.billId ? (
    <>
      <Link
        to="/console/bills/$customerId/$invoiceId"
        params={{ customerId: d.customerId, invoiceId: d.billId }}
        className="underline underline-offset-4"
      >
        {d.billNumber}
      </Link>{" "}
      is not paid.
    </>
  ) : (
    "Nobody has billed its next year."
  );
  if (d.state === SoldDomainState.OUT) {
    const by = d.backEarly && d.backEarlyUntil && `, until ${formatDate(d.backEarlyUntil)}`;
    return (
      <p className="text-fg-muted">
        {d.renewal === DomainRenewal.ENDS ? (
          "Its contract has ended, and its owners can order it back."
        ) : d.renewal === DomainRenewal.RENEWS ? (
          "Its next year is paid."
        ) : (
          <>{bill} Once it is, Innkeeper gets the domain back.</>
        )}{" "}
        That costs you {d.backEarly ? "a year" : "more than a year"} now{by}.
        {d.backUntil && ` It is possible until ${formatDate(d.backUntil)}.`}
      </p>
    );
  }
  if (d.goesBackAt) {
    return (
      <p className="text-fg-muted">
        Its contract is over before its year is. It goes back to its registry on{" "}
        {formatTime(d.goesBackAt)}.
      </p>
    );
  }
  if (d.renewal === DomainRenewal.ENDS) {
    return (
      <p className="text-fg-muted">Its contract ends, so it is not renewed and runs out then.</p>
    );
  }
  if (d.renewal === DomainRenewal.TRUSTED) {
    return (
      <p className="text-fg-muted">{bill} It is renewed all the same, two days before it ends.</p>
    );
  }
  if (d.renewal !== DomainRenewal.UNPAID) return null;
  return (
    <Notice tone="warning">
      {bill} It runs out on {until}, unless they pay, or you have it renewed.
    </Notice>
  );
}
