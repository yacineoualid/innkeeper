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
import {
  Button,
  Card,
  Columns,
  Dialog,
  Field,
  Notice,
  PageHead,
  Rule,
  Rules,
  Skeleton,
  Switch,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { inWords, shortTime } from "../../lib/format.ts";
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
  const [adds, setAdds] = useState<string>();
  useAsked("never", ({ fill = "" }) => setAdds(fill), canManage && !!data);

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
  const on = data?.settings?.on ?? false;
  const head = (
    <PageHead title="Guard">
      {data &&
        `${
          !on
            ? "It is off, and nobody is shut out."
            : data.banned === 0
              ? "It is on, and nobody is shut out now."
              : `It is on. ${data.banned === 1 ? "One address is" : `${data.banned.toLocaleString("en")} addresses are`} shut out now.`
        } Strangers try passwords on every server of the Internet, all day.`}
    </PageHead>
  );
  if (isPending || !data) {
    return (
      <div className="flex flex-col gap-5">
        {head}
        {isPending ? (
          <Skeleton className="h-64" />
        ) : (
          <Notice tone="danger">{errorMessage(error)}</Notice>
        )}
      </div>
    );
  }

  const client = createClient(GuardService, transport);
  const never = data.settings?.never ?? [];
  const set = (what: string, change: { on?: boolean; never?: NeverBanned[] }) =>
    run(what, () =>
      stepUp(() =>
        client.setGuard({ settings: create(GuardSettingsSchema, { on, never, ...change }) }),
      ),
    );
  return (
    <div className="flex flex-col gap-5">
      {head}
      {problem && adds === undefined && <Notice tone="danger">{problem}</Notice>}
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
      <Columns
        beside={
          <>
            <Rules label="How it works">
              <Rule
                name="Whoever fails to sign in"
                holds={on ? "Is shut out for a while" : "Can go on trying"}
                action={
                  <Switch
                    label="Ban addresses that fail to sign in"
                    hideLabel
                    checked={on}
                    disabled={!canManage || busy !== ""}
                    onChange={(v) => void set("on", { on: v })}
                  />
                }
              >
                {on
                  ? "After five failed connections over SSH within ten minutes, ten at the panel, or thirty wrong passwords of mail or FTP programs. Turned off, all bans end."
                  : "Five failed connections over SSH within ten minutes, ten at the panel, or thirty wrong passwords of mail or FTP programs would be enough."}
              </Rule>
              <Rule
                name="Never shut out"
                holds={
                  never.length === 0
                    ? "Nobody is on your list"
                    : never.length === 1
                      ? "One of yours is on your list"
                      : `${inWords(never.length)} of yours are on your list`
                }
                action={canManage && <Button onClick={() => setAdds("")}>Add one…</Button>}
                below={
                  never.length > 0 && (
                    <ul aria-label="Never banned" className="divide-y divide-line">
                      {never.map((n) => (
                        <li
                          key={n.address}
                          className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2"
                        >
                          <span className="min-w-0 flex-1">
                            <span className="font-mono text-xs break-all">{n.address}</span>{" "}
                            {n.note && (
                              <span className="block break-words text-fg-muted">{n.note}</span>
                            )}
                          </span>
                          {canManage && (
                            <Button
                              size="sm"
                              busy={busy === n.address}
                              disabled={busy !== ""}
                              aria-label={`Remove ${n.address} from the list`}
                              onClick={() =>
                                void set(n.address, { never: never.filter((o) => o !== n) })
                              }
                            >
                              Remove
                            </Button>
                          )}
                        </li>
                      ))}
                    </ul>
                  )
                }
              >
                Besides these, your servers never are, nor addresses from which an administrator
                signed in to the panel, or somebody other than a project over SSH, in the last 30
                days.
              </Rule>
            </Rules>
            {data.spared.length > 0 && <SparedCard spared={data.spared} />}
          </>
        }
      >
        <Card
          title="Who is shut out"
          description="They cannot reach SSH, this panel, the port for servers, or where mail and FTP programs sign in. Your sites stay open to them."
        >
          <div className="flex flex-col gap-4">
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
                          aria-label={`Let in again: ${b.address}`}
                          onClick={() => void run(b.id, () => client.liftBan({ id: b.id }))}
                        >
                          Let in again
                        </Button>
                      )
                    : undefined
                }
              />
            ) : (
              <p>{on ? "Nobody is shut out now." : "Nobody is shut out while this is off."}</p>
            )}
            {data.banned > data.bans.length && (
              <p className="text-fg-muted">
                These are the {data.bans.length} newest of {data.banned.toLocaleString("en")}.
              </p>
            )}
            {data.ended.length > 0 && (
              <details>
                <summary className="w-fit cursor-pointer rounded-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
                  Those who were
                </summary>
                <div className="mt-3">
                  <Bans label="Bans that are over" bans={data.ended} />
                </div>
              </details>
            )}
          </div>
        </Card>
      </Columns>
      {adds !== undefined && (
        <AddNever
          fill={adds}
          busy={busy === "add"}
          problem={problem}
          onClose={() => {
            setAdds(undefined);
            setProblem(undefined);
          }}
          onAdd={async (n) => {
            if (await set("add", { never: [...never, n] })) setAdds(undefined);
          }}
        />
      )}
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
    <ul aria-label={label} className="divide-y divide-line border-t border-line">
      {bans.map((b) => (
        <li
          key={b.id}
          className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 py-2"
        >
          <div className="min-w-0 flex-[1_1_14rem]">
            <p className="font-mono text-xs font-medium break-all">{b.address}</p>
            <p className="text-fg-muted">
              {signInName(b.service, b.server)}, {b.failures} times. Since {shortTime(b.beganAt)}
              {b.liftedAt
                ? `, and let in again at ${shortTime(b.liftedAt)}`
                : `, until ${shortTime(b.endsAt)}`}
            </p>
          </div>
          {actions?.(b)}
        </li>
      ))}
    </ul>
  );
}

function SparedCard({ spared }: { spared: Spared[] }) {
  return (
    <Card
      title="Failed often, and not shut out"
      description="Look into these: somebody may have an old key or password in a program, or one of your servers may have been broken into."
    >
      <ul aria-label="Failed often, and not shut out" className="divide-y divide-line">
        {spared.map((s) => (
          <li key={s.address} className="py-2 first:pt-0">
            <p>
              <span className="font-mono text-xs break-all">{s.address}</span>:{" "}
              {signInName(s.service, s.server)}, {s.failures} times, last at {shortTime(s.at)}
            </p>
            <p className="text-fg-muted">{sparedReason(s.reason)}.</p>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function AddNever({
  fill,
  busy,
  problem,
  onClose,
  onAdd,
}: {
  /** The address that somebody came with. */
  fill: string;
  busy: boolean;
  problem: string | undefined;
  onClose: () => void;
  onAdd: (n: NeverBanned) => Promise<void>;
}) {
  const form = useId();
  const [address, setAddress] = useState(fill);
  const [note, setNote] = useState("");
  async function add(e: FormEvent) {
    e.preventDefault();
    await onAdd(create(NeverBannedSchema, { address: address.trim(), note: note.trim() }));
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => !open && !busy && onClose()}
      title="Never ban an address"
      description="Such as that of your office. Whoever is there can try passwords for as long as they like."
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" form={form} variant="primary" busy={busy}>
            Never ban it
          </Button>
        </>
      }
    >
      <form
        id={form}
        aria-label="Never ban an address"
        onSubmit={(e) => void add(e)}
        className="flex flex-col gap-4"
      >
        <Field
          label="Address or network"
          value={address}
          onChange={(e) => setAddress(e.target.value)}
          hint="Such as 192.0.2.7, or 192.0.2.0/24 for a network."
          required
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label="Whose it is"
          value={note}
          onChange={(e) => setNote(e.target.value)}
          hint="So that you know in a year why it is there."
          maxLength={100}
          autoComplete="off"
        />
        {problem && <Notice tone="danger">{problem}</Notice>}
      </form>
    </Dialog>
  );
}
