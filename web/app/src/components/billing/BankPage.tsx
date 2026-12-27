// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type BankEntry,
  BankService,
  type BankTable,
  CustomerService,
  InvoiceService,
  InvoiceState,
  type LoadBankFileResponse,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { type BankColumn, bankColumns, matchText } from "../../lib/bank.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

/** What came in on the bank account, and which bills it paid (ADR-0047, decision 13). */
export function BankPage({ canManage }: { canManage: boolean }) {
  return (
    <>
      {canManage && <LoadCard />}
      <CameInCard canManage={canManage} />
    </>
  );
}

/** What a request has room for. */
const largest = 3_000_000;

function LoadCard() {
  const transport = useTransport();
  const queries = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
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

  return (
    <Card
      title="The bank's file"
      description="Download the statement of your account from your bank, and load it here. Innkeeper finds the bills that were paid, and you book them."
    >
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">
          The format CAMT (XML, or an archive of such files) says the most. A table (CSV) is fine,
          too. The same file twice does no harm.
        </p>
        <input
          ref={input}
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
        <div>
          <Button busy={busy && !table} onClick={() => input.current?.click()}>
            Load a file…
          </Button>
        </div>
        {table && content && (
          <TableForm
            key={table.header.join()}
            table={table}
            busy={busy}
            onDone={(columns) => void load(content, columns)}
            onCancel={() => setTable(undefined)}
          />
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {done && <Loaded result={done} />}
      </div>
    </Card>
  );
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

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

interface Choice {
  customerId: string;
  customerName: string;
  invoiceId: string;
  invoiceNumber: string;
}

function CameInCard({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(BankService.method.listBankEntries);
  // What somebody chose for an entry, and which ones they took the tick from.
  const [choices, setChoices] = useState<Record<string, Choice>>({});
  const [left, setLeft] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [problems, setProblems] = useState<Record<string, string>>({});
  const [booked, setBooked] = useState<number>();
  const entries = data?.entries ?? [];
  const choiceOf = (e: BankEntry): Choice | undefined =>
    choices[e.id] ?? (e.customerId ? e : undefined);
  // What the payment service paid out is in the books already, and no customer's.
  const isPayout = (e: BankEntry) => e.payoutId !== "" && !choices[e.id];
  const isTicked = (e: BankEntry) =>
    (choiceOf(e) !== undefined || isPayout(e)) &&
    (left[e.id] === undefined ? isSure(e) : !left[e.id]);
  const isSure = (e: BankEntry) => e.certain || choices[e.id] !== undefined;
  const ticked = entries.filter(isTicked);

  async function book() {
    setBusy(true);
    setProblem(undefined);
    setBooked(undefined);
    try {
      const res = await createClient(BankService, transport).bookBankEntries({
        bookings: ticked.map((e) =>
          isPayout(e)
            ? { entryId: e.id, payoutId: e.payoutId }
            : {
                entryId: e.id,
                customerId: choiceOf(e)?.customerId ?? "",
                invoiceId: choiceOf(e)?.invoiceId ?? "",
              },
        ),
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

  return (
    <Card
      title="What came in"
      description="Payments that nobody booked yet. Those with a tick are clear. Look at the others."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {booked !== undefined && booked > 0 && (
          <Notice tone="success">{count(booked, "payment is", "payments are")} booked.</Notice>
        )}
        {data && entries.length === 0 && <p className="text-fg-muted">Nothing waits.</p>}
        {entries.length > 0 && (
          <ul aria-label="What came in" className="divide-y divide-line">
            {entries.map((e) => (
              <EntryItem
                key={e.id}
                entry={e}
                choice={choices[e.id]}
                ticked={isTicked(e)}
                problem={problems[e.id]}
                canManage={canManage}
                onTick={(on) => setLeft({ ...left, [e.id]: !on })}
                onChoose={(c) => {
                  setChoices({ ...choices, [e.id]: c });
                  setLeft({ ...left, [e.id]: false });
                }}
              />
            ))}
          </ul>
        )}
        {data && data.all > entries.length && (
          <p className="text-sm text-fg-muted">
            {data.all - entries.length} more come once these are booked.
          </p>
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
        {canManage && entries.length > 0 && (
          <div>
            <Button
              variant="primary"
              busy={busy}
              disabled={ticked.length === 0}
              onClick={() => void book()}
            >
              Book {count(ticked.length, "payment", "payments")}
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}

function EntryItem({
  entry: e,
  choice,
  ticked,
  problem,
  canManage,
  onTick,
  onChoose,
}: {
  entry: BankEntry;
  /** What somebody chose in place of what Innkeeper thinks. */
  choice?: Choice;
  ticked: boolean;
  problem?: string;
  canManage: boolean;
  onTick: (on: boolean) => void;
  onChoose: (choice: Choice) => void;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [doing, setDoing] = useState<"choose" | "aside">();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const whose = choice ?? (e.customerId ? e : undefined);
  const payout = !choice && e.payoutId !== "";
  const name = e.payer || "Nobody said who paid";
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

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        {canManage ? (
          <Checkbox
            label={name}
            checked={ticked}
            disabled={!whose && !payout}
            onChange={(event) => onTick(event.target.checked)}
          />
        ) : (
          <span className="text-sm font-medium break-words">{name}</span>
        )}
        <span className="font-medium tabular-nums">{e.amount && moneyText(e.amount)}</span>
      </div>
      <div className={canManage ? "ps-7" : ""}>
        <div className="min-w-0 text-sm">
          <p className="break-words text-fg-muted">
            {e.bookedOn && formatDate(e.bookedOn)}
            {(e.text || e.reference) && ` · ${[e.reference, e.text].filter(Boolean).join(" · ")}`}
          </p>
          <p className="mt-1 flex flex-wrap items-center gap-2 break-words">
            {whose ? (
              <>
                <span>
                  {whose.invoiceNumber ? `${whose.invoiceNumber} of ` : ""}
                  {whose.customerName}
                </span>
                {!choice && !e.certain && <Badge tone="warning">Look at it</Badge>}
              </>
            ) : payout ? (
              <>
                <span>What Stripe paid out to you</span>
                {!e.certain && <Badge tone="warning">Look at it</Badge>}
              </>
            ) : (
              <Badge tone="warning">Whose is it?</Badge>
            )}
          </p>
          {!choice && <p className="text-fg-muted">{matchText(e)}</p>}
          {problem && <p className="text-danger-fg">{problem}</p>}
        </div>
      </div>
      {canManage && !doing && (
        <div className="flex flex-wrap gap-2 ps-7">
          <Button aria-label={`Choose for ${what}`} onClick={() => setDoing("choose")}>
            {whose || payout ? "Something else…" : "Choose…"}
          </Button>
          <Button aria-label={`${what} is no customer's`} onClick={() => setDoing("aside")}>
            No customer's…
          </Button>
        </div>
      )}
      {doing === "choose" && (
        <ChooseForm
          onDone={(c) => {
            onChoose(c);
            setDoing(undefined);
          }}
          onCancel={() => setDoing(undefined)}
        />
      )}
      {doing === "aside" && (
        <Notice tone="warning" title="Take it off the list?">
          <div className="flex flex-col gap-3">
            <p>
              Do so for money that is no customer's, such as from the tax office. Innkeeper forgets
              who sent it, and the entry does not come back.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button variant="danger" busy={busy} onClick={() => void setAside()}>
                Take it off the list
              </Button>
              <Button onClick={() => setDoing(undefined)} disabled={busy}>
                Cancel
              </Button>
            </div>
            {error && <p>{error}</p>}
          </div>
        </Notice>
      )}
    </li>
  );
}

/** Chooses whose a payment is, and for which bill. */
function ChooseForm({
  onDone,
  onCancel,
}: {
  onDone: (choice: Choice) => void;
  onCancel: () => void;
}) {
  const customers = useQuery(CustomerService.method.listCustomers).data?.customers ?? [];
  const [customerId, setCustomerId] = useState("");
  const [invoiceId, setInvoiceId] = useState("");
  const bills = useQuery(
    InvoiceService.method.listInvoices,
    { customerId },
    { enabled: customerId !== "" },
  );
  const open =
    bills.data?.invoices.filter(
      (i) => i.state === InvoiceState.OPEN || i.state === InvoiceState.OVERDUE,
    ) ?? [];
  return (
    <form
      aria-label="Whose is it"
      noValidate
      className="flex flex-col gap-3 rounded-md border border-line p-3"
      onSubmit={(e) => {
        e.preventDefault();
        const customer = customers.find((c) => c.id === customerId);
        if (!customer) return;
        onDone({
          customerId,
          customerName: customer.name,
          invoiceId,
          invoiceNumber: open.find((i) => i.id === invoiceId)?.number ?? "",
        });
      }}
    >
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2">
        <SelectField
          label="Customer"
          value={customerId}
          onChange={(e) => {
            setCustomerId(e.target.value);
            setInvoiceId("");
          }}
        >
          <option value="" disabled>
            Choose…
          </option>
          {customers.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </SelectField>
        <SelectField
          label="Bill"
          disabled={!customerId}
          value={invoiceId}
          onChange={(e) => setInvoiceId(e.target.value)}
        >
          <option value="">Those that are due first</option>
          {open.map((i) => (
            <option key={i.id} value={i.id}>
              {i.number}
              {i.owed && `, ${moneyText(i.owed)}`}
            </option>
          ))}
        </SelectField>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={!customerId}>
          It is theirs
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
