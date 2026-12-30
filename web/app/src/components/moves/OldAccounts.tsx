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
  Card,
  Checkbox,
  Dialog,
  DialogClose,
  Field,
  Notice,
  SelectField,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { canCompare, compares } from "../../lib/comparisons.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import {
  canCome,
  canFetch,
  find,
  isShown,
  type Shown,
  type Sorting,
  shortWords,
} from "../../lib/oldServers.ts";
import { named } from "../../lib/resellers.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { canSwitch, switchTrouble, switchWaits } from "../../lib/switches.ts";
import { useAction } from "../domains/useAction.ts";
import { TimeZones } from "../panel/TimeZones.tsx";
import { useHasPlans } from "../plans/PlanChoice.tsx";
import { ComparisonBadge } from "./ComparisonCard.tsx";
import { State } from "./MoveList.tsx";
import { SwitchBadge } from "./SwitchCard.tsx";
import { SwitchDialog } from "./SwitchDialog.tsx";

const filters: { value: Shown; label: string }[] = [
  { value: "all", label: "All" },
  { value: "there", label: "Not here yet" },
  { value: "coming", label: "Coming" },
  { value: "decide", label: "Wait for you" },
  { value: "here", label: "Here, not live" },
  { value: "live", label: "Live" },
  { value: "worse", label: "Worse here" },
  { value: "switching", label: "Being switched over, or waiting for it" },
  { value: "trouble", label: "Switch did not work" },
];

/** How many rows are shown before somebody asks for more. */
const page = 100;

/** The accounts of an old server, to choose from (ADR-0063, decisions 6 to 12). */
export function OldAccounts({
  data,
  onChange,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const client = createClient(OldServerService, transport);
  const moves = createClient(MoveService, transport);
  const switcher = createClient(SwitchService, transport);
  const { busy, error, run } = useAction(onChange);
  const [words, setWords] = useState("");
  const [shown, setShown] = useState<Shown>("all");
  const [by, setBy] = useState<Sorting>("name");
  const [most, setMost] = useState(page);
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [told, setTold] = useState("");
  const [held, setHeld] = useState<SwitchHeld[]>([]);
  const id = data.server?.id ?? "";
  const found = find(data.accounts, words, shown, by);
  // An account that went on meanwhile is no longer among those that were chosen.
  const picked = data.accounts.filter((a) => chosen.has(a.user));
  const come = picked.filter(canCome);
  const fetch = picked.filter(canFetch);
  const compare = picked.filter((a) => canCompare(a.move));
  const ready = picked.flatMap((a) => (a.move && canSwitch(a.move) ? [a.move] : []));
  const waits = picked.filter((a) => switchWaits(a.move?.switch));
  const canBeChosen = (a: OldAccount) =>
    canCome(a) || canFetch(a) || canCompare(a.move) || switchWaits(a.move?.switch);
  const open = found.filter(canBeChosen);
  const all = open.length > 0 && open.every((a) => chosen.has(a.user));
  const undecided = [
    ...new Set(
      come
        .map((a) => data.packages.find((p) => p.name === a.package))
        .filter((p) => p && !p.planId && !p.withoutPlan)
        .map((p) => p?.name ?? ""),
    ),
  ];
  const choose = (users: string[], on: boolean) => {
    const next = new Set(chosen);
    for (const u of users) {
      if (on) next.add(u);
      else next.delete(u);
    }
    setChosen(next);
    setTold("");
    setHeld([]);
  };
  const done = (what: string) => {
    setChosen(new Set());
    setTold(what);
  };
  return (
    <Card title="Accounts">
      <div className="flex flex-col gap-4">
        <div className="grid gap-4 sm:grid-cols-[1fr_12rem_12rem]">
          <Field
            label="Find"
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
            label="Show"
            value={shown}
            onChange={(e) => {
              setShown(e.target.value as Shown);
              setMost(page);
            }}
          >
            {filters.map((f) => (
              <option key={f.value} value={f.value}>
                {f.label} ({data.accounts.filter((a) => isShown(a, f.value)).length})
              </option>
            ))}
          </SelectField>
          <SelectField
            label="In order of"
            value={by}
            onChange={(e) => setBy(e.target.value as Sorting)}
          >
            <option value="name">Name</option>
            <option value="domain">Domain</option>
            <option value="size">Size</option>
          </SelectField>
        </div>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Checkbox
            label={`Choose all ${open.length} of these`}
            checked={all}
            disabled={open.length === 0}
            onChange={(e) =>
              choose(
                open.map((a) => a.user),
                e.target.checked,
              )
            }
          />
          <Bring
            accounts={come}
            undecided={undecided}
            busy={busy === "bring"}
            onBring={async (what) => {
              const ok = await run("bring", () =>
                client.bringAccounts({ id, users: come.map((a) => a.user), ...what }),
              );
              if (ok) {
                done(
                  come.length === 1
                    ? "It is in the queue."
                    : `${come.length} accounts are in the queue.`,
                );
              }
            }}
          />
          <Button
            disabled={fetch.length === 0}
            busy={busy === "fetch"}
            onClick={async () => {
              const ok = await run("fetch", () =>
                client.fetchChanges({ id, users: fetch.map((a) => a.user) }),
              );
              if (ok) done("What has changed is in the queue.");
            }}
          >
            Fetch what has changed{fetch.length > 0 ? ` for ${fetch.length}` : ""}
          </Button>
          <Button
            disabled={compare.length === 0}
            busy={busy === "compare"}
            onClick={async () => {
              const ok = await run("compare", () =>
                moves.compareMoves({ ids: compare.map((a) => a.move?.id ?? "") }),
              );
              if (ok) done("They are compared, a few at a time.");
            }}
          >
            Compare{compare.length > 0 ? ` ${compare.length}` : ""}
          </Button>
          {data.accounts.some((a) => canSwitch(a.move)) && (
            <>
              <Button
                disabled={ready.length === 0}
                busy={busy === "ready"}
                onClick={async () => {
                  const ok = await run("ready", () =>
                    switcher.getReady({ ids: ready.map((m) => m.id) }),
                  );
                  if (ok) done("Their DNS records get ready, one account after the other.");
                }}
              >
                Get {ready.length > 0 ? `${ready.length} ` : ""}ready for the switch
              </Button>
              <SwitchDialog
                moves={ready}
                host={data.server?.host ?? ""}
                busy={busy === "switch"}
                error={busy === "" ? error : undefined}
                onSwitch={async (what) => {
                  let wait: SwitchHeld[] = [];
                  const ok = await run("switch", async () => {
                    const got = await switcher.switchOver({ ids: ready.map((m) => m.id), ...what });
                    wait = got.held;
                  });
                  if (!ok) return false;
                  const n = ready.length - wait.length;
                  done(
                    n === 0
                      ? ""
                      : what.notBefore
                        ? `${n} ${n === 1 ? "account is" : "accounts are"} switched over then.`
                        : `${n} ${n === 1 ? "account is switched over" : "accounts are switched over, a few at a time"}.`,
                  );
                  setHeld(wait);
                  return true;
                }}
              />
            </>
          )}
          {waits.length > 0 && (
            <Button
              busy={busy === "cancel"}
              onClick={async () => {
                const ok = await run("cancel", () =>
                  switcher.cancelSwitches({ ids: waits.map((a) => a.move?.id ?? "") }),
                );
                if (ok) done(waits.length === 1 ? "It is cancelled." : "They are cancelled.");
              }}
            >
              Cancel {waits.length === 1 ? "its switch" : `${waits.length} switches`}
            </Button>
          )}
        </div>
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
        {found.length === 0 ? (
          <p className="text-fg-muted">There is no such account.</p>
        ) : (
          <ul aria-label="Accounts" className="divide-y divide-line">
            {found.slice(0, most).map((a) => (
              <Row
                key={a.user}
                account={a}
                checked={chosen.has(a.user)}
                disabled={!canBeChosen(a)}
                onCheck={(on) => choose([a.user], on)}
              />
            ))}
          </ul>
        )}
        {found.length > most && (
          <Button className="self-start" onClick={() => setMost(most + page)}>
            Show {Math.min(page, found.length - most)} more of {found.length}
          </Button>
        )}
      </div>
    </Card>
  );
}

function Row({
  account: a,
  checked,
  disabled,
  onCheck,
}: {
  account: OldAccount;
  checked: boolean;
  disabled: boolean;
  onCheck: (on: boolean) => void;
}) {
  const m = a.move;
  const more = a.domains.length;
  return (
    <li className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3">
      <div className="flex min-w-0 flex-1 basis-72 items-start gap-3">
        <input
          type="checkbox"
          aria-label={`Choose ${a.user}`}
          checked={checked}
          disabled={disabled}
          onChange={(e) => onCheck(e.target.checked)}
          className="mt-1 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-60"
        />
        <div className="min-w-0">
          <p className="break-words">
            <span className="font-medium">{a.user}</span>{" "}
            <span className="text-fg-muted">
              {a.domain}
              {more > 0 && ` and ${more} more`}
            </span>
          </p>
          <p className="text-xs break-words text-fg-muted">
            {[
              formatBytes(a.bytes),
              a.package || "no package",
              a.phpVersions.length > 0 ? `PHP ${a.phpVersions.join(", ")}` : "",
              a.owns > 0 ? `reseller of ${a.owns} ${a.owns === 1 ? "account" : "accounts"}` : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
          {a.notes.map((n) => (
            <p key={n.text} className="mt-1 text-xs break-words">
              <span
                className={
                  n.kind === OldAccountNoteKind.DECIDE
                    ? "font-medium text-danger-fg"
                    : "font-medium text-fg-muted"
                }
              >
                {n.kind === OldAccountNoteKind.DECIDE ? "To decide:" : "Good to know:"}
              </span>{" "}
              {n.text}
            </p>
          ))}
          {m?.problem && <p className="mt-1 text-xs break-words text-danger-fg">{m.problem}</p>}
          {switchTrouble(m?.switch) && m?.switch?.problem && (
            <p className="mt-1 text-xs break-words text-danger-fg">{m.switch.problem}</p>
          )}
        </div>
      </div>
      {m && (
        <div className="flex flex-col items-start gap-1 sm:items-end">
          <span className="flex flex-wrap items-center gap-2">
            <SwitchBadge move={m} />
            {!m.switch?.here && <ComparisonBadge move={m} />}
            <State move={m} />
            <Link
              to="/console/moves/$moveId"
              params={{ moveId: m.id }}
              aria-label={`Show it: ${a.user}`}
              className="font-medium underline underline-offset-4"
            >
              Show it
            </Link>
          </span>
          <span className="text-xs text-fg-muted">
            {[
              shortWords(m) || (compares(m.comparison) ? "is being compared" : ""),
              m.bytesRead > 0n ? formatBytes(m.bytesRead) : "",
              shortWords(m) === "" && m.fetchedAt ? `as of ${formatTime(m.fetchedAt)}` : "",
            ]
              .filter(Boolean)
              .join(", ")}
          </span>
        </div>
      )}
    </li>
  );
}

function Bring({
  accounts,
  undecided,
  busy,
  onBring,
}: {
  accounts: OldAccount[];
  undecided: string[];
  busy: boolean;
  onBring: (what: { customerId: string; timeZone: string }) => Promise<void>;
}) {
  const me = useCurrentUser().data;
  const enabled = useHasPlans() && can(me, Permission.CustomersRead);
  const { data } = useQuery(CustomerService.method.listCustomers, {}, { enabled });
  const [asking, setAsking] = useState(false);
  const [customerId, setCustomerId] = useState("");
  const [timeZone, setTimeZone] = useState(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  );
  const n = accounts.length;
  const total = accounts.reduce((sum, a) => sum + a.bytes, 0n);
  const what = n === 1 ? (accounts[0]?.user ?? "") : `${n} accounts`;
  return (
    <Dialog
      title={`Bring ${what} here?`}
      description={`${formatBytes(total)} in all. Each becomes a project that is closed to visitors, with its jobs stopped, until it goes live. If something has to be decided about one, it waits for you, and the next one goes on.`}
      open={asking}
      onOpenChange={setAsking}
      trigger={
        <Button variant="primary" disabled={n === 0}>
          Bring {n === 0 ? "accounts" : what} here
        </Button>
      }
      footer={
        <>
          <DialogClose asChild>
            <Button>Not now</Button>
          </DialogClose>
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
            {named(data?.customers ?? []).map((c) => (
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
