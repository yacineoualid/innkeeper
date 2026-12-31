// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Ban,
  type GetGuardResponse,
  GuardService,
  GuardSettingsSchema,
  type NeverBanned,
  NeverBannedSchema,
  type Spared,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, PrimaryButton, Switch } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { signInName, sparedReason } from "../../lib/guard.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Failed sign-ins, and who is banned for them (ADR-0029, decisions 12 to 16). */
export function Guard({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const stepUp = useStepUp();
  const { data, error, isPending } = useQuery(
    GuardService.method.getGuard,
    {},
    { refetchInterval: 15_000, retry: false },
  );
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();

  /** Runs a call, and reports whether it went well. */
  async function run(what: string, call: () => Promise<unknown>): Promise<boolean> {
    setBusy(what);
    setProblem(undefined);
    try {
      await call();
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setProblem(errorMessage(e));
      return false;
    } finally {
      setBusy("");
      await queryClient.invalidateQueries();
    }
  }
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (!data) return <Notice tone="danger">{errorMessage(error)}</Notice>;

  const client = createClient(GuardService, transport);
  const never = data.settings?.never ?? [];
  const on = data.settings?.on ?? false;
  const set = (what: string, change: { on?: boolean; never?: NeverBanned[] }) =>
    run(what, () =>
      stepUp(() =>
        client.setGuard({ settings: create(GuardSettingsSchema, { on, never, ...change }) }),
      ),
    );
  return (
    <div className="flex flex-col gap-4">
      {problem && <Notice tone="danger">{problem}</Notice>}
      {data.problems.map((p) => (
        <Notice key={p.nodeId} tone="danger">
          Bans do not work on{" "}
          <Link
            to="/console/servers/$serverId"
            params={{ serverId: p.nodeId }}
            className="font-medium underline underline-offset-4"
          >
            {p.server}
          </Link>
          : {p.message}.
        </Notice>
      ))}
      {data.passwordServers.length > 0 && (
        <Notice tone="warning" title={`${data.passwordServers.join(", ")}: SSH takes passwords`}>
          Bans slow down whoever guesses them, but not many addresses that try one password each.
          With keys alone, guessing is hopeless. Once you can sign in with a key, set{" "}
          <code className="font-mono">PasswordAuthentication no</code> for sshd.
        </Notice>
      )}
      <Card
        title="Banned addresses"
        description="They cannot reach SSH, this panel, the port for servers, or where mail and FTP programs sign in. Your sites stay open to them."
        actions={
          <Badge tone={on ? "success" : "warning"}>{on ? `${data.banned} banned` : "Off"}</Badge>
        }
      >
        <div className="flex flex-col gap-4 text-sm">
          <LastDay data={data} />
          {data.bans.length > 0 ? (
            <Bans
              label="Banned addresses"
              bans={data.bans}
              actions={
                canManage
                  ? (b) => (
                      <Button
                        size="sm"
                        busy={busy === b.id}
                        disabled={busy !== ""}
                        aria-label={`Lift the ban of ${b.address}`}
                        onClick={() => void run(b.id, () => client.liftBan({ id: b.id }))}
                      >
                        Lift
                      </Button>
                    )
                  : undefined
              }
            />
          ) : (
            <p>{on ? "Nobody is banned now." : "Nobody is banned while this is off."}</p>
          )}
          {data.banned > data.bans.length && (
            <p className="text-fg-muted">The {data.bans.length} newest of them.</p>
          )}
          {data.ended.length > 0 && (
            <details>
              <summary className="w-fit cursor-pointer rounded text-fg-muted underline-offset-4 hover:underline">
                Bans that are over
              </summary>
              <div className="mt-3">
                <Bans label="Bans that are over" bans={data.ended} />
              </div>
            </details>
          )}
          {canManage && (
            <Switch
              label="Ban addresses that fail to sign in"
              hint="Five failed connections over SSH within ten minutes, ten at the panel, or thirty wrong passwords of mail or FTP programs. Turned off, all bans end."
              checked={on}
              disabled={busy !== ""}
              onChange={(v) => void set("on", { on: v })}
            />
          )}
        </div>
      </Card>
      {data.spared.length > 0 && <SparedCard spared={data.spared} />}
      <Card
        title="Never banned"
        description="Besides these, your servers are never banned, nor are addresses from which an administrator signed in to the panel, or somebody other than a project over SSH, in the last 30 days."
      >
        <div className="flex flex-col gap-4 text-sm">
          {never.length > 0 && (
            <ul aria-label="Never banned" className="flex flex-col">
              {never.map((n) => (
                <li
                  key={n.address}
                  className="flex flex-wrap items-center gap-x-3 gap-y-1 border-line border-t py-2 first:border-t-0"
                >
                  <span className="font-mono break-all">{n.address}</span>
                  <span className="min-w-0 flex-1 break-words text-fg-muted">{n.note}</span>
                  {canManage && (
                    <Button
                      size="sm"
                      busy={busy === n.address}
                      disabled={busy !== ""}
                      aria-label={`Remove ${n.address} from the list`}
                      onClick={() => void set(n.address, { never: never.filter((o) => o !== n) })}
                    >
                      Remove
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {canManage ? (
            <AddNever busy={busy === "add"} onAdd={(n) => set("add", { never: [...never, n] })} />
          ) : (
            never.length === 0 && <p className="text-fg-muted">The list is empty.</p>
          )}
        </div>
      </Card>
    </div>
  );
}

/** How many sign-ins failed in the last 24 hours. */
function LastDay({ data }: { data: GetGuardResponse }) {
  const counts = data.lastDay.filter((c) => c.count > 0n);
  return (
    <p>
      Failed sign-ins in the last 24 hours:{" "}
      {counts.length === 0
        ? "none."
        : `${counts.map((c) => `${signInName(c.service)} ${c.count.toLocaleString()}`).join(", ")}.`}
    </p>
  );
}

function Bans({
  label,
  bans,
  actions,
}: {
  label: string;
  bans: Ban[];
  actions?: (b: Ban) => ReactNode;
}) {
  return (
    <div className="relative overflow-x-auto">
      <table aria-label={label} className="w-full">
        <thead className="text-fg-muted">
          <tr>
            <Head first>Address</Head>
            <Head>Tried</Head>
            <Head>Failed</Head>
            <Head>Since</Head>
            <Head>Until</Head>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {bans.map((b) => (
            <tr key={b.id} className="border-line border-t">
              <td className="py-1.5 pe-3 font-mono whitespace-nowrap">{b.address}</td>
              <td className="px-3 py-1.5 whitespace-nowrap">{signInName(b.service, b.server)}</td>
              <td className="px-3 py-1.5 whitespace-nowrap tabular-nums">{b.failures} times</td>
              <td className="px-3 py-1.5 whitespace-nowrap">{formatTime(b.beganAt)}</td>
              <td className="px-3 py-1.5 whitespace-nowrap">
                {b.liftedAt ? `${formatTime(b.liftedAt)}, lifted` : formatTime(b.endsAt)}
              </td>
              {actions && <td className="py-1 text-end">{actions(b)}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Head({ first = false, children }: { first?: boolean; children: ReactNode }) {
  return (
    <th scope="col" className={`py-1.5 text-start font-medium ${first ? "pe-3" : "px-3"}`}>
      {children}
    </th>
  );
}

function SparedCard({ spared }: { spared: Spared[] }) {
  return (
    <Card
      title="Failed often, but not banned"
      description="Look into these: somebody may have an old key or password in a program, or one of your servers may have been broken into."
    >
      <ul aria-label="Failed often, but not banned" className="flex flex-col text-sm">
        {spared.map((s) => (
          <li key={s.address} className="border-line border-t py-2 first:border-t-0">
            <p>
              <span className="font-mono break-all">{s.address}</span>:{" "}
              {signInName(s.service, s.server)}, {s.failures} times, last at {formatTime(s.at)}
            </p>
            <p className="text-fg-muted">{sparedReason(s.reason)}.</p>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function AddNever({ busy, onAdd }: { busy: boolean; onAdd: (n: NeverBanned) => Promise<boolean> }) {
  const [address, setAddress] = useState("");
  const [note, setNote] = useState("");
  useAsked("never", ({ fill = "" }) => setAddress(fill));
  async function add(e: FormEvent) {
    e.preventDefault();
    if (await onAdd(create(NeverBannedSchema, { address: address.trim(), note: note.trim() }))) {
      setAddress("");
      setNote("");
    }
  }
  return (
    <form
      aria-label="Never ban an address"
      onSubmit={(e) => void add(e)}
      className="flex flex-wrap items-end gap-3"
    >
      <Field
        label="Address or network"
        value={address}
        onChange={(e) => setAddress(e.target.value)}
        placeholder="192.0.2.0/24"
        required
        autoComplete="off"
        spellCheck={false}
      />
      <Field
        label="Whose it is"
        value={note}
        onChange={(e) => setNote(e.target.value)}
        maxLength={100}
        autoComplete="off"
      />
      <PrimaryButton busy={busy}>Never ban it</PrimaryButton>
    </form>
  );
}
