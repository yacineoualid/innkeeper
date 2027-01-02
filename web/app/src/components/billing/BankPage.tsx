// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type BankEntry,
  BankService,
  type BankTable,
  GatewayService,
  type LoadBankFileResponse,
} from "@innkeeper/api";
import {
  Button,
  Card,
  Checkbox,
  Dialog,
  EmptyState,
  Notice,
  PageHead,
  SelectField,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Landmark } from "lucide-react";
import { useRef, useState } from "react";
import { type BankColumn, bankColumns, matchText } from "../../lib/bank.ts";
import { errorMessage } from "../../lib/errors.ts";
import { calendarDay, inWords } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { type Choice, ChooseForm } from "./ChooseForm.tsx";
import { FraudWarnings } from "./FraudWarnings.tsx";
import { GatewayMoney } from "./GatewayMoney.tsx";
import { LostPayments } from "./LostPayments.tsx";
import { OddPayments } from "./OddPayments.tsx";

/** What a request has room for. */
const largest = 3_000_000;

/** What somebody said of an entry: whose it is, or that it is the payout that it seems to be. */
type Said = { choice: Choice } | "payout";

/**
 * What came in: first what a person has to look at, then what is clear and is booked with one click (ADR-0047,
 * decision 13; ADR-0084).
 */
export function BankPage({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(BankService.method.listBankEntries);
  const gateway = useQuery(GatewayService.method.readGateway, {}).data;
  const [said, setSaid] = useState<Record<string, Said>>({});
  /** Those from which somebody took the tick. */
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [problems, setProblems] = useState<Record<string, string>>({});
  const [booked, setBooked] = useState<number>();
  const file = useFile();
  const entries = data?.entries ?? [];
  const isClear = (e: BankEntry) => e.certain || said[e.id] !== undefined;
  const odd = entries.filter((e) => !isClear(e));
  const clear = entries.filter(isClear);
  const ticked = clear.filter((e) => !left.has(e.id));
  const n = data?.all ?? 0;

  async function book() {
    setBusy(true);
    setProblem(undefined);
    setBooked(undefined);
    try {
      const res = await createClient(BankService, transport).bookBankEntries({
        bookings: ticked.map((e) => {
          const whose = whoseOf(e, said[e.id]);
          return whose
            ? { entryId: e.id, customerId: whose.customerId, invoiceId: whose.invoiceId }
            : { entryId: e.id, payoutId: e.payoutId };
        }),
      });
      setBooked(res.booked);
      setProblems(Object.fromEntries(res.problems.map((p) => [p.entryId, p.problem])));
      await queries.invalidateQueries();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const tick = (id: string, on: boolean) =>
    setLeft((was) => {
      const next = new Set(was);
      if (on) next.delete(id);
      else next.add(id);
      return next;
    });
  const say = (id: string, what: Said) => {
    setSaid((was) => ({ ...was, [id]: what }));
    tick(id, true);
  };

  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Payments"
        actions={
          canManage && (
            <>
              <Button
                variant={data && entries.length === 0 ? "primary" : "secondary"}
                busy={file.busy && !file.table}
                onClick={file.ask}
              >
                Load a file…
              </Button>
              {clear.length > 0 && (
                <Button
                  variant="primary"
                  busy={busy}
                  disabled={ticked.length === 0}
                  onClick={() => void book()}
                >
                  Book {count(ticked.length, "payment", "payments")}
                </Button>
              )}
            </>
          )
        }
      >
        {data && inAll(n, clear.length, odd.length)}
      </PageHead>
      {file.input}
      {file.table && file.content && (
        <TableForm
          key={file.table.header.join()}
          table={file.table}
          busy={file.busy}
          onDone={file.again}
          onCancel={file.stop}
        />
      )}
      {file.error && <Notice tone="danger">{file.error}</Notice>}
      {file.done && <Loaded result={file.done} />}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {booked !== undefined && booked > 0 && (
        <Notice tone="success">{count(booked, "payment is", "payments are")} booked.</Notice>
      )}
      {problem && <Notice tone="danger">{problem}</Notice>}
      {data && entries.length === 0 && (
        <EmptyState icon={<Landmark size={28} />} title="Nothing waits to be booked">
          Download the statement of your account from your bank, and load it here. Innkeeper finds
          the bills that were paid, and you book them. The format CAMT says the most. A table (CSV)
          is fine, too, and the same file twice does no harm.
        </EmptyState>
      )}
      {odd.length > 0 && (
        <Card
          title={
            odd.length === 1
              ? "Look at this one"
              : `Look at these ${inWords(odd.length).toLowerCase()}`
          }
        >
          <ul aria-label="Look at these" className="divide-y divide-line">
            {odd.map((e) => (
              <Odd
                key={e.id}
                entry={e}
                problem={problems[e.id]}
                canManage={canManage}
                onSay={(what) => say(e.id, what)}
              />
            ))}
          </ul>
        </Card>
      )}
      {clear.length > 0 && (
        <section aria-label="These are clear" className="flex flex-col gap-2.5">
          <h2 className="text-lg font-semibold">These are clear</h2>
          <ul
            aria-label="These are clear"
            className="divide-y divide-line rounded-xl border border-line bg-surface px-5"
          >
            {clear.map((e) => (
              <Clear
                key={e.id}
                entry={e}
                said={said[e.id]}
                ticked={!left.has(e.id)}
                problem={problems[e.id]}
                canManage={canManage}
                onTick={(on) => tick(e.id, on)}
                onSay={(what) => say(e.id, what)}
              />
            ))}
          </ul>
        </section>
      )}
      {data && n > entries.length && (
        <p className="text-sm text-fg-muted">
          {n - entries.length} more come once these are booked.
        </p>
      )}
      <FraudWarnings canManage={canManage} />
      {(gateway?.odd.length ?? 0) > 0 && <OddPayments payments={gateway?.odd ?? []} />}
      {(gateway?.lost.length ?? 0) > 0 && (
        <LostPayments payments={gateway?.lost ?? []} canManage={canManage} />
      )}
      <GatewayMoney canManage={canManage} connected={!!gateway?.gateway?.real} />
    </div>
  );
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** How many wait, and how many of them need a look. */
function inAll(all: number, clear: number, odd: number): string {
  if (all === 0) return "All that came is booked.";
  const came = all === 1 ? "One payment waits" : `${inWords(all)} payments wait`;
  if (odd === 0) return `${came}, and ${all === 1 ? "it is" : "all are"} clear.`;
  if (clear === 0) return `${came}. Look at ${all === 1 ? "it" : "them"} first.`;
  return `${came}. ${inWords(clear)} ${clear === 1 ? "is" : "are"} clear.`;
}

/** Whose somebody says it is, or Innkeeper thinks. Undefined for nobody's, and for a payout. */
const whoseOf = (e: BankEntry, said: Said | undefined): Choice | undefined =>
  typeof said === "object" ? said.choice : e.payoutId === "" && e.customerId !== "" ? e : undefined;

/** Loads a file of the bank, and asks once what the columns of its table are. */
function useFile() {
  const transport = useTransport();
  const queries = useQueryClient();
  const ref = useRef<HTMLInputElement>(null);
  const [content, setContent] = useState<Uint8Array>();
  const [table, setTable] = useState<BankTable>();
  const [done, setDone] = useState<LoadBankFileResponse>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function load(file: Uint8Array, columns?: BankTable["columns"]) {
    setBusy(true);
    setError(undefined);
    setDone(undefined);
    try {
      const res = await createClient(BankService, transport).loadBankFile({
        content: file,
        columns,
      });
      setContent(res.table ? file : undefined);
      setTable(res.table);
      if (!res.table) {
        setDone(res);
        await queries.invalidateQueries();
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function choose(file: File) {
    setTable(undefined);
    if (file.size > largest) {
      return setError(
        "The file is larger than 3 MB. Pack it into an archive (ZIP), or take a shorter time.",
      );
    }
    await load(new Uint8Array(await file.arrayBuffer()));
  }
  const input = (
    <input
      ref={ref}
      type="file"
      hidden
      aria-label="The bank's file"
      accept=".xml,.zip,.csv,.txt,.052,.053,.054"
      onChange={(e) => {
        const file = e.target.files?.[0];
        e.target.value = "";
        if (file) void choose(file);
      }}
    />
  );
  return {
    input,
    ask: () => ref.current?.click(),
    again: (columns: NonNullable<BankTable["columns"]>) => content && void load(content, columns),
    stop: () => setTable(undefined),
    content,
    table,
    done,
    busy,
    error,
  };
}

function Loaded({ result: r }: { result: LoadBankFileResponse }) {
  return (
    <Notice tone={r.otherAccount ? "warning" : "success"}>
      {r.added === 0
        ? "Nothing new came in."
        : `${count(r.added, "new payment is", "new payments are")} on the list.`}
      {r.known > 0 && ` ${count(r.known, "was", "were")} there already.`}
      {r.out > 0 &&
        ` ${count(r.out, "other entry is", "other entries are")} no money that came, such as what you paid yourself.`}
      {r.otherAccount &&
        ` The file is about the account ${r.otherAccount}, which is not the one on your bills.`}
    </Notice>
  );
}

/** Asks what the columns of a table are, with what they probably are filled in. */
function TableForm({
  table,
  busy,
  onDone,
  onCancel,
}: {
  table: BankTable;
  busy: boolean;
  onDone: (columns: NonNullable<BankTable["columns"]>) => void;
  onCancel: () => void;
}) {
  const [columns, setColumns] = useState(() => table.columns);
  if (!columns) return null;
  const set = (column: BankColumn, value: number) => setColumns({ ...columns, [column]: value });
  return (
    <form
      aria-label="What the columns are"
      noValidate
      className="flex flex-col gap-4 rounded-md border border-line p-3"
      onSubmit={(e) => {
        e.preventDefault();
        onDone(columns);
      }}
    >
      <p className="text-sm">
        Each bank writes its tables in its own way. Look whether the columns are right. The next
        time, Innkeeper knows them.
      </p>
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <caption className="sr-only">The first rows of the file</caption>
          <thead>
            <tr className="border-b border-line text-start text-fg-muted">
              {table.header.map((h, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: columns stay where they are
                <th key={i} scope="col" className="py-1 pe-4 text-start font-medium">
                  {h || `Column ${i + 1}`}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {table.rows.map((r, n) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: rows stay where they are
              <tr key={n} className="border-b border-line align-top">
                {r.cells.map((c, i) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: columns stay where they are
                  <td key={i} className="max-w-60 truncate py-1 pe-4">
                    {c}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {bankColumns.map((c) => (
          <SelectField
            key={c.id}
            label={c.label}
            hint={c.hint}
            value={columns[c.id]}
            onChange={(e) => set(c.id, Number(e.target.value))}
          >
            <option value={0}>{c.needed ? "Choose…" : "None"}</option>
            {table.header.map((h, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: columns stay where they are
              <option key={i} value={i + 1}>
                {h || `Column ${i + 1}`}
              </option>
            ))}
          </SelectField>
        ))}
      </div>
      <Checkbox
        label="The month comes before the day, as in 12/31/2027"
        checked={columns.monthFirst}
        onChange={(e) => setColumns({ ...columns, monthFirst: e.target.checked })}
      />
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          variant="primary"
          busy={busy}
          disabled={columns.date === 0 || columns.amount === 0}
        >
          Load it
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

const nameOf = (e: BankEntry) => e.payer || "Nobody said who paid";

/** When it came, and what the bank says of it. */
const saysOf = (e: BankEntry) =>
  [e.bookedOn && calendarDay(e.bookedOn), e.reference, e.text && `“${e.text}”`]
    .filter(Boolean)
    .join(" · ");

interface EntryProps {
  entry: BankEntry;
  problem?: string;
  canManage: boolean;
  onSay: (what: Said) => void;
}

/** One that a person has to look at: what it may be, and a button for that. */
function Odd({ entry: e, problem, canManage, onSay }: EntryProps) {
  const whose = whoseOf(e, undefined);
  const payout = e.payoutId !== "";
  const what = `${e.amount ? moneyText(e.amount) : ""} from ${e.payer || "somebody"}`;
  const [window, setWindow] = useState<"choose" | "aside">();
  return (
    <li className="flex flex-wrap items-center gap-x-5 gap-y-3 py-4 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-[1_1_15rem] [overflow-wrap:anywhere]">
        <p className="font-semibold">{nameOf(e)}</p>
        <p className="text-fg-muted">{saysOf(e)}</p>
      </div>
      <p className="w-24 text-end text-base font-semibold whitespace-nowrap tabular-nums max-sm:text-start">
        {e.amount && moneyText(e.amount)}
      </p>
      <div className="flex min-w-0 flex-[1_1_20rem] flex-col gap-2">
        <p className="[overflow-wrap:anywhere]">
          <span>
            {payout
              ? "Perhaps what Stripe paid out to you"
              : whose
                ? `Perhaps ${whose.invoiceNumber ? `${whose.invoiceNumber} of ` : ""}${whose.customerName}`
                : "Whose is it?"}
          </span>
          <span className="block text-fg-muted">{matchText(e)}</span>
          {problem && <span className="block text-danger-fg">{problem}</span>}
        </p>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            {(whose || payout) && (
              <Button
                aria-label={`Yes, that one: ${what}`}
                onClick={() => onSay(whose ? { choice: whose } : "payout")}
              >
                Yes, that one
              </Button>
            )}
            <Button
              aria-label={`${whose || payout ? "Another bill…" : "Choose…"} For ${what}`}
              onClick={() => setWindow("choose")}
            >
              {whose || payout ? "Another bill…" : "Choose…"}
            </Button>
            <Button aria-label={`No customer’s… ${what}`} onClick={() => setWindow("aside")}>
              No customer’s…
            </Button>
          </div>
        )}
      </div>
      <Windows entry={e} open={window} onClose={() => setWindow(undefined)} onSay={onSay} />
    </li>
  );
}

/** One that fits, or of which somebody said whose it is: it is booked with the others. */
function Clear({
  entry: e,
  said,
  ticked,
  problem,
  canManage,
  onTick,
  onSay,
}: EntryProps & { said?: Said; ticked: boolean; onTick: (on: boolean) => void }) {
  const whose = whoseOf(e, said);
  const [window, setWindow] = useState<"choose" | "aside">();
  const to = whose
    ? `${whose.invoiceNumber ? `${whose.invoiceNumber} of ` : ""}${whose.customerName}`
    : "What Stripe paid out to you";
  const what = `${e.amount ? moneyText(e.amount) : ""} from ${e.payer || "somebody"}`;
  return (
    <li className="flex flex-wrap items-center gap-x-5 gap-y-1.5 py-2.5 text-sm">
      <div className="min-w-0 flex-[1_1_14rem] [overflow-wrap:anywhere]">
        {canManage ? (
          <Checkbox
            label={nameOf(e)}
            hint={saysOf(e)}
            checked={ticked}
            onChange={(event) => onTick(event.target.checked)}
          />
        ) : (
          <>
            <p className="font-medium">{nameOf(e)}</p>
            <p className="text-fg-muted">{saysOf(e)}</p>
          </>
        )}
      </div>
      <div className="min-w-0 flex-[1_1_14rem] [overflow-wrap:anywhere] max-sm:ps-7">
        <p className="font-medium">{to}</p>
        <p className="text-fg-muted">{said ? "You said so." : matchText(e)}</p>
        {problem && <p className="text-danger-fg">{problem}</p>}
      </div>
      <p className="text-end font-semibold whitespace-nowrap tabular-nums max-sm:flex-1 max-sm:ps-7 max-sm:text-start sm:w-24">
        {e.amount && moneyText(e.amount)}
      </p>
      {canManage && (
        <Button aria-label={`Change… ${what}`} onClick={() => setWindow("choose")}>
          Change…
        </Button>
      )}
      <Windows entry={e} open={window} onClose={() => setWindow(undefined)} onSay={onSay} />
    </li>
  );
}

/** Says whose it is, or that it is no customer's. */
function Windows({
  entry: e,
  open,
  onClose,
  onSay,
}: {
  entry: BankEntry;
  open: "choose" | "aside" | undefined;
  onClose: () => void;
  onSay: (what: Said) => void;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const what = `${e.amount ? moneyText(e.amount) : ""} from ${e.payer || "somebody"}`;
  async function setAside() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(BankService, transport).setAsideBankEntries({ entryIds: [e.id] });
      await queries.invalidateQueries();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  }
  if (open === "choose") {
    return (
      <Dialog open onOpenChange={(to) => !to && onClose()} title="Whose is it?" description={what}>
        <ChooseForm
          bare
          onDone={(choice) => {
            onSay({ choice });
            onClose();
          }}
          onCancel={onClose}
        />
      </Dialog>
    );
  }
  if (open !== "aside") return null;
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title="Take it off the list?"
      description={`${what}. Do so for money that is no customer’s, such as from the tax office. Innkeeper forgets who sent it, and the entry does not come back.`}
      footer={
        <>
          <Button variant="danger" busy={busy} onClick={() => void setAside()}>
            Take it off the list
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}
