// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { DomainKey, type SoldDomain, SoldDomainService, SoldDomainState } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, type Tone } from "@innkeeper/ui";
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
  const { data, error, refetch } = useQuery(
    SoldDomainService.method.listSoldDomains,
    {},
    { refetchInterval: (q) => (q.state.data?.domains.some(underway) ? AGAIN : false) },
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
  const there = fits.filter((d) => !underway(d) && !d.stuck && !over(d));
  const gone = fits.filter((d) => !d.stuck && over(d));
  const shown = all ? there : there.slice(0, SHOWN);
  const list = (label: string, domains: SoldDomain[]) => (
    <ul aria-label={label} className="divide-y divide-line">
      {domains.map((d) => (
        <Item key={d.id} domain={d} canManage={canManage} onChange={refetch} />
      ))}
    </ul>
  );
  return (
    <Card title="Domains of your customers" description="Those that were ordered here.">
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
  );
}

const states: Record<SoldDomainState, { tone: Tone; text: string }> = {
  [SoldDomainState.UNSPECIFIED]: { tone: "neutral", text: "" },
  [SoldDomainState.ORDERED]: { tone: "info", text: "Ordered" },
  [SoldDomainState.ASKED]: { tone: "info", text: "Being registered" },
  [SoldDomainState.ACTIVE]: { tone: "success", text: "Registered" },
  [SoldDomainState.LOST]: { tone: "neutral", text: "Could not be had" },
  [SoldDomainState.ENDED]: { tone: "neutral", text: "Ended" },
};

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
  const [busy, setBusy] = useState<"retry" | "give up">();
  const [error, setError] = useState<string>();
  async function run(what: "retry" | "give up") {
    setBusy(what);
    setError(undefined);
    try {
      if (what === "retry") await client.retrySoldDomain({ id: d.id });
      else await client.giveUpSoldDomain({ id: d.id });
      await onChange();
      setAsked(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  const facts = [
    d.state === SoldDomainState.ACTIVE && d.endsAt
      ? `until ${formatDate(d.endsAt)}`
      : d.orderedAt && `ordered ${formatTime(d.orderedAt)}`,
    `at ${registrarInfo(d.registrar).name}${d.trial ? ", for trying out" : ""}`,
    d.projectName
      ? `DNS in the project ${d.projectName}`
      : d.nameServers.length > 0 && `DNS at ${d.nameServers.join(", ")}`,
  ].filter(Boolean);
  const state = states[d.state];
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-medium break-all">{d.name}</span>
        {d.stuck ? (
          <Badge tone="warning">Needs you</Badge>
        ) : (
          <Badge tone={state.tone}>{state.text}</Badge>
        )}
        <Link
          to="/console/customers/$customerId"
          params={{ customerId: d.customerId }}
          className="underline underline-offset-4"
        >
          {d.customerName}
        </Link>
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
      {d.proofBy && (
        <Notice tone="warning">
          The holder has to confirm {d.holderEmail || "their email address"} by{" "}
          {formatDate(d.proofBy)}, or it stops working. The registrar wrote to them.
        </Notice>
      )}
      {d.key === DomainKey.REFUSED && d.state === SoldDomainState.ACTIVE && (
        <p className="text-fg-muted">
          The registrar does not take the key of its DNS, so its DNS is not signed.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && underway(d) && !asked && (
        <div className="flex flex-wrap gap-3">
          <Button
            busy={busy === "retry"}
            aria-label={`Go on now: ${d.name}`}
            onClick={() => void run("retry")}
          >
            Go on now
          </Button>
          <Button
            disabled={!!busy}
            aria-label={`Give up…: ${d.name}`}
            onClick={() => setAsked(true)}
          >
            Give up…
          </Button>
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
