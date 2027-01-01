// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Registrar, type RegistrarKind, RegistrarService } from "@innkeeper/api";
import { Button, Card, Checkbox, Dialog, Field, Notice, PageHead } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { type RegistrarInfo, registrarInfo, registrars } from "../../lib/registrars.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { Endings } from "./Endings.tsx";
import { SoldDomains } from "./SoldDomains.tsx";
import { UnsoldDomains } from "./UnsoldDomains.tsx";

/** Selling domains (ADR-0053): the endings with their prices, and the accounts with registrars. */
export function DomainsPage({ canManage }: { canManage: boolean }) {
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(RegistrarService.method.listRegistrars, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  const others = registrars.filter((r) => !data.registrars.some((x) => x.kind === r.kind));
  const names = data.registrars.map((r) => registrarInfo(r.kind).name);
  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Domains">
        {names.length === 0
          ? "You sell them as a reseller of a registrar. None is connected yet."
          : `You sell them with ${names.join(" and ")}.`}
      </PageHead>
      <SoldDomains canManage={canManage} />
      {data.registrars.length > 0 && (
        <UnsoldDomains
          canManage={canManage}
          onGiven={() => queries.invalidateQueries({ refetchType: "all" })}
        />
      )}
      {data.registrars.length > 0 && <Endings registrars={data.registrars} canManage={canManage} />}
      {data.registrars.map((r) => (
        <Connected key={r.id} registrar={r} canManage={canManage} />
      ))}
      {others.length > 0 && (
        <Others others={others} none={others.length === registrars.length} canManage={canManage} />
      )}
    </div>
  );
}

function Out({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className="underline underline-offset-4">
      {children}
    </a>
  );
}

/** Registrars with which the host has no account here yet. */
function Others({
  others,
  none,
  canManage,
}: {
  others: RegistrarInfo[];
  none: boolean;
  canManage: boolean;
}) {
  const [open, setOpen] = useState<RegistrarKind>();
  const chosen = others.find((o) => o.kind === open);
  return (
    <Card
      title={none ? "Sell domains" : "Another registrar"}
      description={
        none
          ? "You sell domains as a reseller of a registrar, with an account of your own there. You put money into it, and each domain is paid from that."
          : "With a second one, each ending can come from where it is cheaper."
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        {!canManage && none && <p>No registrar is connected.</p>}
        {canManage && (
          <ul aria-label="Registrars" className="flex flex-col divide-y divide-line">
            {others.map((o) => (
              <li
                key={o.kind}
                className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
              >
                <span className="min-w-0">
                  <Out href={o.site}>{o.name}</Out>
                  <span className="text-fg-muted">, {o.about}</span>
                </span>
                <Button onClick={() => setOpen(o.kind)}>Connect {o.name}…</Button>
              </li>
            ))}
          </ul>
        )}
        {chosen && <ConnectForm info={chosen} onDone={() => setOpen(undefined)} />}
      </div>
    </Card>
  );
}

function ConnectForm({
  info,
  now,
  onDone,
}: {
  info: RegistrarInfo;
  /** The account that is connected, of which the secret is another one now. */
  now?: Registrar;
  onDone: () => void;
}) {
  const id = useId();
  const client = createClient(RegistrarService, useTransport());
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const [username, setUsername] = useState(now?.username ?? "");
  const [secret, setSecret] = useState("");
  const [trial, setTrial] = useState(now?.trial ?? false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!username.trim() || !secret.trim()) return setError(`Enter both: ${info.both}.`);
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => client.connectRegistrar({ kind: info.kind, username, secret, trial }));
      await queries.invalidateQueries();
      onDone();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onDone()}
      title={now ? info.replace.replace("…", "") : `Connect ${info.name}`}
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            {now ? "Replace it" : "Connect"}
          </Button>
          <Button onClick={onDone} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={submit}
        noValidate
        aria-label={`Connect ${info.name}`}
        className="flex flex-col gap-4"
      >
        <ol className="flex list-decimal flex-col gap-2 pl-5">
          {(trial ? info.trialSteps : info.steps).map((s) => (
            <li key={s}>{s}</li>
          ))}
        </ol>
        {!now && (
          <Checkbox
            label="It is an account for trying out"
            hint="Nothing that is registered with it is in the world, and it costs nothing."
            checked={trial}
            onChange={(e) => setTrial(e.target.checked)}
          />
        )}
        <Field
          label={info.usernameLabel}
          autoComplete="off"
          spellCheck={false}
          autoCapitalize="none"
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
        <Field
          label={info.secretLabel}
          hint="Nobody can read it here again."
          type="password"
          autoComplete="new-password"
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}

function Connected({ registrar: r, canManage }: { registrar: Registrar; canManage: boolean }) {
  const info = registrarInfo(r.kind);
  const client = createClient(RegistrarService, useTransport());
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const [open, setOpen] = useState<"secret" | "end">();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  async function run(what: string, action: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await stepUp(action);
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  const short =
    !!r.renewsFor &&
    r.renewsFor.currency === r.balance?.currency &&
    r.renewsFor.units > r.balance.units;
  return (
    <Card title={info.name}>
      <div className="flex flex-col gap-4 text-sm">
        {r.trial && (
          <Notice tone="warning" title="This is for trying out">
            Nothing that is registered with this account is in the world.
          </Notice>
        )}
        {r.problem && (
          <Notice
            tone="danger"
            title={
              r.problemSince &&
              `Since ${formatTime(r.problemSince)}, nobody can order a domain here`
            }
          >
            {r.problem}
          </Notice>
        )}
        <dl className="grid gap-x-6 gap-y-2 sm:grid-cols-[max-content_1fr]">
          <dt className="text-fg-muted">Account</dt>
          <dd className="break-words">
            {r.accountName ? `${r.accountName} (${r.accountId})` : r.accountId}
            {r.connectedAt && `, connected on ${formatDate(r.connectedAt)}`}
          </dd>
          {r.accountId !== r.username && (
            <>
              <dt className="text-fg-muted">{info.usernameLabel}</dt>
              <dd className="break-words">{r.username}</dd>
            </>
          )}
          <dt className="text-fg-muted">Money there</dt>
          <dd>
            {r.balance && <span className="tabular-nums">{moneyText(r.balance)}</span>}
            {r.checkedAt && (
              <span className="text-fg-muted">, as of {formatTime(r.checkedAt)}</span>
            )}
          </dd>
          {r.renews > 0 && (
            <>
              <dt className="text-fg-muted">To renew within 30 days</dt>
              <dd>
                {r.renews === 1 ? "1 domain" : `${r.renews} domains`}
                {r.renewsFor && (
                  <>
                    {" for "}
                    <span className="tabular-nums">{moneyText(r.renewsFor)}</span>
                  </>
                )}
              </dd>
            </>
          )}
        </dl>
        {short && (
          <Notice tone="warning" title={`Put money into your account at ${info.name}`}>
            It does not reach for the domains that have to be renewed soon. What cannot be renewed
            stops working.
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button
              busy={busy === "check"}
              onClick={() => void run("check", () => client.checkRegistrar({ id: r.id }))}
            >
              Look again
            </Button>
            <Button onClick={() => setOpen("secret")}>{info.replace}</Button>
            <Button onClick={() => setOpen("end")}>Disconnect…</Button>
          </div>
        )}
        {open === "secret" && <ConnectForm info={info} now={r} onDone={() => setOpen(undefined)} />}
        {open === "end" && (
          <Dialog
            open
            onOpenChange={(to) => !to && !busy && setOpen(undefined)}
            title={`Disconnect ${info.name}?`}
            description={`Innkeeper forgets the ${info.secretLabel.toLowerCase()}. Domains that are registered there stay registered, and Innkeeper cannot renew or change them any more.`}
            footer={
              <>
                <Button
                  variant="danger"
                  busy={busy === "end"}
                  onClick={() => void run("end", () => client.disconnectRegistrar({ id: r.id }))}
                >
                  Disconnect {info.name}
                </Button>
                <Button disabled={busy !== ""} onClick={() => setOpen(undefined)}>
                  Cancel
                </Button>
              </>
            }
          >
            {error && <Notice tone="danger">{error}</Notice>}
          </Dialog>
        )}
      </div>
    </Card>
  );
}
