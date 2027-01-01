// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  CustomerService,
  type GetOldServerResponse,
  MoveService,
  type OldAccount,
  OldAccountNoteKind,
  OldServerService,
  type SwitchHeld,
  SwitchService,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  Checkbox,
  cx,
  Dialog,
  Field,
  Notice,
  SegmentedControl,
  SelectField,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { canCompare } from "../../lib/comparisons.ts";
import { formatBytes } from "../../lib/nodes.ts";
import {
  canCome,
  canFetch,
  countGroups,
  find,
  type Group,
  groupOf,
  groups,
  type Sorting,
  whereWords,
} from "../../lib/oldServers.ts";
import { named } from "../../lib/resellers.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { canSwitch, switchTrouble, switchWaits } from "../../lib/switches.ts";
import { useWide } from "../../lib/wide.ts";
import { useAction } from "../domains/useAction.ts";
import { TimeZones } from "../panel/TimeZones.tsx";
import { useHasPlans } from "../plans/PlanChoice.tsx";
import { SwitchDialog } from "./SwitchDialog.tsx";

/** How many rows are shown before somebody asks for more. */
const page = 50;

/** What is done with many accounts at once, and what came of it. */
export function useManyAccounts(data: GetOldServerResponse, onChange: () => Promise<unknown>) {
  const transport = useTransport();
  const client = createClient(OldServerService, transport);
  const moves = createClient(MoveService, transport);
  const switcher = createClient(SwitchService, transport);
  const { busy, error, run } = useAction(onChange);
  const [told, setTold] = useState("");
  const [held, setHeld] = useState<SwitchHeld[]>([]);
  const id = data.server?.id ?? "";
  const ids = (of: OldAccount[]) => of.map((a) => a.move?.id ?? "");
  const names = (of: OldAccount[]) => of.map((a) => a.user);

  async function act(what: string, does: () => Promise<unknown>, said: string) {
    setTold("");
    setHeld([]);
    const ok = await run(what, does);
    if (ok) setTold(said);
    return ok;
  }
  return {
    busy,
    error,
    forget: () => {
      setTold("");
      setHeld([]);
    },
    bring: (of: OldAccount[], what: { customerId: string; timeZone: string }) =>
      act(
        "bring",
        () => client.bringAccounts({ id, users: names(of), ...what }),
        of.length === 1 ? "It is in the queue." : `${of.length} accounts are in the queue.`,
      ),
    fetch: (of: OldAccount[]) =>
      act(
        "fetch",
        () => client.fetchChanges({ id, users: names(of) }),
        "What has changed is in the queue.",
      ),
    compare: (of: OldAccount[]) =>
      act(
        "compare",
        () => moves.compareMoves({ ids: ids(of) }),
        "They are compared, a few at a time.",
      ),
    ready: (of: OldAccount[]) =>
      act(
        "ready",
        () => switcher.getReady({ ids: ids(of) }),
        "Their DNS records get ready, one account after the other.",
      ),
    cancel: (of: OldAccount[]) =>
      act(
        "cancel",
        () => switcher.cancelSwitches({ ids: ids(of) }),
        of.length === 1 ? "It is cancelled." : "They are cancelled.",
      ),
    switch: async (
      of: OldAccount[],
      what: Parameters<Parameters<typeof SwitchDialog>[0]["onSwitch"]>[0],
    ) => {
      let wait: SwitchHeld[] = [];
      const ok = await act(
        "switch",
        async () => {
          wait = (await switcher.switchOver({ ids: ids(of), ...what })).held;
        },
        "",
      );
      if (!ok) return false;
      const n = of.length - wait.length;
      setTold(
        n === 0
          ? ""
          : what.notBefore
            ? `${n} ${n === 1 ? "account is" : "accounts are"} switched over then.`
            : `${n} ${n === 1 ? "account is switched over" : "accounts are switched over, a few at a time"}.`,
      );
      setHeld(wait);
      return true;
    },
    says: (error || told || held.length > 0) && (
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{error}</Notice>}
        {told && <Notice tone="success">{told}</Notice>}
        {held.length > 0 && (
          <Notice
            tone="warning"
            title={
              held.length === 1
                ? "One was left as it is"
                : `${held.length} accounts were left as they are`
            }
          >
            <ul className="list-disc ps-5">
              {held.map((h) => (
                <li key={h.id} className="break-words">
                  {data.accounts.find((a) => a.move?.id === h.id)?.user}: {h.why}
                </li>
              ))}
            </ul>
          </Notice>
        )}
      </div>
    ),
  };
}

export type Many = ReturnType<typeof useManyAccounts>;

const canBeChosen = (a: OldAccount) =>
  canCome(a) || canFetch(a) || canCompare(a.move) || switchWaits(a.move?.switch);

/** The accounts of an old server, each in one place of its way, those that need somebody first (ADR-0085). */
export function OldAccounts({ data, many }: { data: GetOldServerResponse; many: Many }) {
  const wide = useWide();
  const [words, setWords] = useState("");
  const [group, setGroup] = useState<Group | "all">("all");
  const [by, setBy] = useState<Sorting>("need");
  const [most, setMost] = useState(page);
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const found = find(data.accounts, words, group, by);
  const shown = found.slice(0, most);
  const n = countGroups(data.accounts);
  // An account that went on meanwhile is no longer among those that were chosen.
  const picked = data.accounts.filter((a) => chosen.has(a.user));
  const open = found.filter(canBeChosen);
  const choose = (users: string[], on: boolean) => {
    const next = new Set(chosen);
    for (const u of users) {
      if (on) next.add(u);
      else next.delete(u);
    }
    setChosen(next);
    many.forget();
  };
  const row = { chosen, onCheck: (a: OldAccount, on: boolean) => choose([a.user], on) };
  return (
    <section aria-label="Accounts" className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <SegmentedControl
          legend="Where they are"
          hideLegend
          name="group"
          value={group}
          onChange={(g) => {
            setGroup(g);
            setMost(page);
          }}
          options={[
            { value: "all", label: "All" },
            ...(["need", "ready", "here", "way", "there", "live"] as const)
              .filter((id) => n[id] > 0)
              .map((id) => ({
                value: id,
                label: `${groups.find((g) => g.id === id)?.name} ${n[id].toLocaleString("en")}`,
              })),
          ]}
        />
        <div className="flex flex-wrap items-end gap-3">
          <Field
            label="Find an account"
            placeholder="a name, a domain or a package"
            value={words}
            onChange={(e) => {
              setWords(e.target.value);
              setMost(page);
            }}
            type="search"
            autoComplete="off"
            spellCheck={false}
          />
          <SelectField
            label="In order of"
            value={by}
            onChange={(e) => setBy(e.target.value as Sorting)}
          >
            <option value="need">What needs you</option>
            <option value="name">Name</option>
            <option value="domain">Domain</option>
            <option value="size">Size</option>
          </SelectField>
        </div>
      </div>
      <div className="flex min-h-10 flex-wrap items-center gap-x-4 gap-y-2">
        <Checkbox
          label={`Choose all ${open.length} of these`}
          checked={open.length > 0 && open.every((a) => chosen.has(a.user))}
          disabled={open.length === 0}
          onChange={(e) =>
            choose(
              open.map((a) => a.user),
              e.target.checked,
            )
          }
        />
        {picked.length > 0 && (
          <WithChosen picked={picked} data={data} many={many} onDone={() => setChosen(new Set())} />
        )}
      </div>
      {found.length === 0 && <p className="text-fg-muted">There is no such account.</p>}
      {found.length > 0 &&
        (wide ? <Table rows={shown} {...row} /> : <List rows={shown} {...row} />)}
      {found.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-fg-muted">
          <p>
            {shown.length} of {data.accounts.length.toLocaleString("en")}
            {by === "need" && n.need > 0 && ", those that need you first"}
          </p>
          {found.length > most && (
            <Button onClick={() => setMost(most + page)}>
              Show {Math.min(page, found.length - most)} more
            </Button>
          )}
        </div>
      )}
    </section>
  );
}

/** What can be done with those that are chosen. */
function WithChosen({
  picked,
  data,
  many,
  onDone,
}: {
  picked: OldAccount[];
  data: GetOldServerResponse;
  many: Many;
  onDone: () => void;
}) {
  const come = picked.filter(canCome);
  const fetch = picked.filter(canFetch);
  const compare = picked.filter((a) => canCompare(a.move));
  const ready = picked.filter((a) => canSwitch(a.move));
  const waits = picked.filter((a) => switchWaits(a.move?.switch));
  const then = async (does: Promise<boolean>) => {
    const ok = await does;
    if (ok) onDone();
    return ok;
  };
  return (
    <>
      {come.length > 0 && (
        <Bring
          accounts={come}
          data={data}
          busy={many.busy === "bring"}
          onBring={(what) => then(many.bring(come, what))}
          trigger={<Button>Bring {come.length} here…</Button>}
        />
      )}
      {fetch.length > 0 && (
        <Button busy={many.busy === "fetch"} onClick={() => void then(many.fetch(fetch))}>
          Fetch what has changed for {fetch.length}
        </Button>
      )}
      {compare.length > 0 && (
        <Button busy={many.busy === "compare"} onClick={() => void then(many.compare(compare))}>
          Compare {compare.length}
        </Button>
      )}
      {ready.length > 0 && (
        <>
          <Button busy={many.busy === "ready"} onClick={() => void then(many.ready(ready))}>
            Get {ready.length} ready for the switch
          </Button>
          <SwitchDialog
            moves={ready.flatMap((a) => (a.move ? [a.move] : []))}
            host={data.server?.host ?? ""}
            busy={many.busy === "switch"}
            error={many.busy === "" ? many.error : undefined}
            onSwitch={(what) => then(many.switch(ready, what))}
            trigger={<Button>Switch {ready.length} over…</Button>}
          />
        </>
      )}
      {waits.length > 0 && (
        <Button busy={many.busy === "cancel"} onClick={() => void then(many.cancel(waits))}>
          Cancel {waits.length === 1 ? "its switch" : `${waits.length} switches`}
        </Button>
      )}
    </>
  );
}

interface Rows {
  rows: OldAccount[];
  chosen: ReadonlySet<string>;
  onCheck: (a: OldAccount, on: boolean) => void;
}

function Choose({ account: a, chosen, onCheck }: { account: OldAccount } & Omit<Rows, "rows">) {
  return (
    <input
      type="checkbox"
      aria-label={`Choose ${a.user}`}
      checked={chosen.has(a.user)}
      disabled={!canBeChosen(a)}
      onChange={(e) => onCheck(a, e.target.checked)}
      className="relative z-10 size-4.5 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-60"
    />
  );
}

function Name({ account: a }: { account: OldAccount }) {
  return a.move ? (
    <Link
      to="/console/moves/$moveId"
      params={{ moveId: a.move.id }}
      className="font-semibold underline underline-offset-4 [overflow-wrap:anywhere]"
    >
      {a.user}
    </Link>
  ) : (
    <span className="font-semibold [overflow-wrap:anywhere]">{a.user}</span>
  );
}

const domainsOf = (a: OldAccount) =>
  `${a.domain}${a.domains.length > 0 ? ` and ${a.domains.length} more` : ""}`;

const about = (a: OldAccount) =>
  [
    a.package || "No package",
    a.phpVersions.length > 0 ? `PHP ${a.phpVersions.join(", ")}` : "",
    a.owns > 0 ? `reseller of ${a.owns} ${a.owns === 1 ? "account" : "accounts"}` : "",
  ]
    .filter(Boolean)
    .join(" · ");

/** Where it is on its way, with what there is to know. */
function Where({ account: a }: { account: OldAccount }) {
  const group = groupOf(a);
  const m = a.move;
  const needs = group === "need";
  const why = switchTrouble(m?.switch) ? m?.switch?.problem : m?.problem;
  return (
    <div className="flex flex-col gap-0.5">
      <span className={cx("flex items-start gap-2", needs && "font-semibold text-danger-fg")}>
        <span
          aria-hidden
          className={cx(
            "mt-1.5 size-2.5 shrink-0 rounded-full",
            {
              need: "bg-danger",
              live: "bg-success-fg",
              there: "bg-line-strong",
              way: "bg-primary",
              here: "bg-primary",
              ready: "bg-primary",
            }[group],
          )}
        />
        {whereWords(a)}
      </span>{" "}
      {why && <span className="ps-4.5 break-words text-danger-fg">{why}</span>}{" "}
      {a.notes.map((note) => (
        <span key={note.text} className="ps-4.5 break-words text-fg-muted">
          {note.kind === OldAccountNoteKind.DECIDE && (
            <span className="font-medium text-danger-fg">To decide: </span>
          )}
          {note.text}
        </span>
      ))}
    </div>
  );
}

function See({ account: a }: { account: OldAccount }) {
  if (groupOf(a) !== "need" || !a.move) return null;
  return (
    <Link
      to="/console/moves/$moveId"
      params={{ moveId: a.move.id }}
      aria-label={`Look at it: ${a.user}`}
      className={buttonClasses({ size: "sm" })}
    >
      Look at it
    </Link>
  );
}

/** The lists of the staff stay dense: a line for each. */
function Table({ rows, ...choice }: Rows) {
  return (
    <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
      <table className="w-full border-collapse">
        <caption className="sr-only">Accounts</caption>
        <thead className="text-fg-muted">
          <tr>
            {["Account", "Package", "How large", "Where it is on its way", ""].map((h) => (
              <th
                key={h}
                scope="col"
                className={cx(
                  "h-9 pe-4 font-medium whitespace-nowrap",
                  h === "How large" ? "text-end" : "text-start",
                )}
              >
                {h || <span className="sr-only">What to do</span>}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-line border-t border-line">
          {rows.map((a) => (
            <tr key={a.user} className="align-top">
              <th scope="row" className="py-2.5 pe-4 text-start font-normal">
                <span className="flex items-start gap-3">
                  <Choose account={a} {...choice} />
                  <span className="min-w-0">
                    <Name account={a} />
                    <span className="block [overflow-wrap:anywhere] text-fg-muted">
                      {domainsOf(a)}
                    </span>
                  </span>
                </span>
              </th>
              <td className="py-2.5 pe-4 text-fg-muted">{about(a)}</td>
              <td className="py-2.5 pe-4 text-end whitespace-nowrap tabular-nums">
                {formatBytes(a.bytes)}
              </td>
              <td className="min-w-56 py-2.5 pe-4">
                <Where account={a} />
              </td>
              <td className="py-2 text-end">
                <See account={a} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function List({ rows, ...choice }: Rows) {
  return (
    <ul
      aria-label="Accounts"
      className="divide-y divide-line rounded-xl border border-line bg-surface px-4 text-sm"
    >
      {rows.map((a) => (
        <li key={a.user} className="flex items-start gap-3 py-3">
          <span className="mt-0.5">
            <Choose account={a} {...choice} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col items-start gap-1">
            <Name account={a} />
            <span className="[overflow-wrap:anywhere] text-fg-muted">
              {domainsOf(a)} · {formatBytes(a.bytes)} · {about(a)}
            </span>
            <Where account={a} />
            <See account={a} />
          </div>
        </li>
      ))}
    </ul>
  );
}

/** Asks whose they become, before accounts are put into the queue. */
export function Bring({
  accounts,
  data,
  busy,
  onBring,
  trigger,
}: {
  accounts: OldAccount[];
  data: GetOldServerResponse;
  busy: boolean;
  onBring: (what: { customerId: string; timeZone: string }) => Promise<boolean>;
  trigger: ReactNode;
}) {
  const me = useCurrentUser().data;
  const enabled = useHasPlans() && can(me, Permission.CustomersRead);
  const { data: customers } = useQuery(CustomerService.method.listCustomers, {}, { enabled });
  const [asking, setAsking] = useState(false);
  const [customerId, setCustomerId] = useState("");
  const [timeZone, setTimeZone] = useState(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  );
  const n = accounts.length;
  const total = accounts.reduce((sum, a) => sum + a.bytes, 0n);
  const what = n === 1 ? (accounts[0]?.user ?? "") : `${n} accounts`;
  const undecided = [
    ...new Set(
      accounts
        .map((a) => data.packages.find((p) => p.name === a.package))
        .filter((p) => p && !p.planId && !p.withoutPlan)
        .map((p) => p?.name ?? ""),
    ),
  ];
  return (
    <Dialog
      title={`Bring ${what} here?`}
      description={`${formatBytes(total)} in all. Each becomes a project that is closed to visitors, with its jobs stopped, until it goes live. If something has to be decided about one, it waits for you, and the next one goes on.`}
      open={asking}
      onOpenChange={setAsking}
      trigger={trigger}
      footer={
        <>
          <Button onClick={() => setAsking(false)}>Not now</Button>
          <Button
            variant="primary"
            busy={busy}
            disabled={undecided.length > 0}
            onClick={async () => {
              await onBring({ customerId, timeZone: timeZone.trim() });
              setAsking(false);
            }}
          >
            Put {n === 1 ? "it" : "them"} into the queue
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        {undecided.length > 0 && (
          <Notice tone="warning">
            Say first which plan the accounts of{" "}
            {undecided.length === 1 ? "this package" : "these packages"} get: {undecided.join(", ")}
            .
          </Notice>
        )}
        {enabled && (
          <SelectField
            label="Customer"
            hint="You can give each project to a customer later, too."
            value={customerId}
            onChange={(e) => setCustomerId(e.target.value)}
          >
            <option value="">Nobody yet</option>
            {named(customers?.customers ?? []).map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
        )}
        <Field
          label="Time zone of their jobs"
          hint="That of the old server."
          value={timeZone}
          onChange={(e) => setTimeZone(e.target.value)}
          list="ik-time-zones"
          autoComplete="off"
          spellCheck={false}
        />
        <TimeZones />
      </div>
    </Dialog>
  );
}
