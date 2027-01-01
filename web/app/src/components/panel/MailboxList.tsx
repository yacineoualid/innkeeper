// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type MailDomain, MailService } from "@innkeeper/api";
import { Button, Checkbox, Field, Heading, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  type Column,
  columnNames,
  guessColumns,
  type Line,
  linesOf,
  mostListed,
  readTable,
  type Table,
} from "../../lib/mailboxList.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { csvOf } from "../../lib/numbers.ts";
import { saveFile } from "../../lib/saveFile.ts";

/** How many are made with one request: each has a password to be hashed. */
const atOnce = 25;
/** The largest file that is read, in bytes. */
const largest = 1 << 20;

interface Made {
  address: string;
  password: string;
}

/** Mailboxes from a list that somebody has (ADR-0061, decision 18). */
export function MailboxList({
  domain: d,
  onChange,
  onClose,
}: {
  domain: MailDomain;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const [table, setTable] = useState<Table>();
  const [made, setMade] = useState<Made[]>([]);
  const [error, setError] = useState<string>();

  function read(from: string) {
    const t = readTable(from);
    setError(
      t.rows.length === 0
        ? "There is no mailbox in it. Write each on a line of its own."
        : t.rows.length > mostListed
          ? `A list has at most ${mostListed.toLocaleString("en")} mailboxes. Make two of it.`
          : undefined,
    );
    if (t.rows.length > 0 && t.rows.length <= mostListed) setTable(t);
  }

  async function choose(file: File) {
    if (file.size > largest) {
      setError("The file is larger than 1 MB. It has to be a table as text (CSV).");
      return;
    }
    const content = await file.text();
    if (content.includes("\0")) {
      setError("This is no text. Save the table as CSV, and choose that file.");
      return;
    }
    setText(content);
    read(content);
  }

  const done = made.length > 0 && !table;
  return (
    <section
      aria-label="Mailboxes from a list"
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <Heading className="font-medium">Add mailboxes from a list</Heading>
      {made.length > 0 && <MadeList domain={d.name} made={made} />}
      {done ? (
        <div>
          <Button onClick={onClose}>Done</Button>
        </div>
      ) : table ? (
        <Lines
          domain={d}
          table={table}
          onMade={async (some, rest) => {
            setMade((was) => [...was, ...some]);
            await onChange();
            // What is not made yet stays, if something came between.
            setTable(rest);
          }}
          onBack={() => setTable(undefined)}
        />
      ) : (
        <>
          <TextArea
            label="One mailbox on each line"
            hint={`The address, and if you want its size in GB and its password, with a comma, a semicolon or a tab between them. A name without an @ is under ${d.name}. Tables from a spreadsheet or from another panel are fine, too: you say what each column is.`}
            value={text}
            onChange={(e) => setText(e.target.value)}
            rows={6}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
          />
          <input
            ref={input}
            type="file"
            hidden
            aria-label="File with the list"
            accept=".csv,.txt,.tsv,text/csv,text/plain"
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (file) void choose(file);
            }}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" onClick={() => read(text)}>
              Look at the list
            </Button>
            <Button onClick={() => input.current?.click()}>Load a file…</Button>
            <Button onClick={onClose}>Cancel</Button>
          </div>
        </>
      )}
    </section>
  );
}

/** What each line becomes, and what is wrong with it, before anything is made. */
function Lines({
  domain: d,
  table: t,
  onMade,
  onBack,
}: {
  domain: MailDomain;
  table: Table;
  onMade: (made: Made[], rest: Table | undefined) => Promise<void>;
  onBack: () => void;
}) {
  const client = createClient(MailService, useTransport());
  const [columns, setColumns] = useState<Column[]>(() => guessColumns(t));
  const [host, setHost] = useState("");
  const [hourly, setHourly] = useState(true);
  // What the control plane found wrong, by the number of the line. It is over once something changes.
  const [found, setFound] = useState<Map<number, string>>();
  const [error, setError] = useState<string>();
  const [at, setAt] = useState<number>();
  const { lines, problems: here } = linesOf(t, columns, { domain: d.name, host, hourly });
  const problems = found?.size ? found : here;
  const bad = [...problems.keys()].sort((a, b) => a - b);
  // Those with something wrong come first.
  const shown = [...bad, ...[...lines.keys()].filter((i) => !problems.has(i))].slice(0, 50);
  const fetches = columns.includes("host") || !!host.trim();
  const busy = at !== undefined;

  function change(set: () => void) {
    set();
    setFound(undefined);
    setError(undefined);
  }

  async function make() {
    setFound(undefined);
    setError(undefined);
    setAt(0);
    const some: Made[] = [];
    let n = 0;
    try {
      const mailboxes = (from: number, to: number) => lines.slice(from, to);
      const all = await client.createMailboxes({
        projectId: d.projectId,
        mailboxes: mailboxes(0, lines.length),
        check: true,
      });
      const wrong = problemsOf(all.results, 0);
      if (wrong.size) {
        setFound(wrong);
        setAt(undefined);
        return;
      }
      for (; n < lines.length; n += atOnce) {
        setAt(n);
        const res = await client.createMailboxes({
          projectId: d.projectId,
          mailboxes: mailboxes(n, n + atOnce),
        });
        const wrong = problemsOf(res.results, n);
        if (wrong.size) throw new Error([...wrong.values()][0]);
        some.push(...res.results.map((r) => ({ address: r.address, password: r.password })));
      }
      await onMade(some, undefined);
    } catch (e) {
      setAt(undefined);
      setError(errorMessage(e));
      // The lines that are left stay, with what somebody said of the columns.
      if (some.length > 0) await onMade(some, { ...t, rows: t.rows.slice(n) });
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <fieldset className="grid gap-3 sm:grid-cols-3">
        <legend className="mb-2 text-sm">What the columns are</legend>
        {columns.map((c, i) => (
          <SelectField
            // biome-ignore lint/suspicious/noArrayIndexKey: a column is its place
            key={i}
            label={t.head?.[i] || `Column ${i + 1}`}
            hint={sample(t, i, c)}
            value={c}
            disabled={busy}
            onChange={(e) => {
              const chosen = e.target.value as Column;
              change(() =>
                setColumns(columns.map((was, j) => (j === i ? chosen : without(was, chosen)))),
              );
            }}
          >
            {Object.entries(columnNames).map(([value, name]) => (
              <option key={value} value={value}>
                {name}
              </option>
            ))}
          </SelectField>
        ))}
      </fieldset>
      <Field
        label="Fetch the mail of all from this server"
        value={host}
        onChange={(e) => change(() => setHost(e.target.value))}
        hint="Leave it empty to begin with empty mailboxes. It takes the password there from the list, or else the one that the mailbox gets here."
        disabled={busy}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        inputMode="url"
      />
      {fetches && (
        <Checkbox
          label="Fetch what is new each hour, for 14 days"
          checked={hourly}
          disabled={busy}
          onChange={(e) => change(() => setHourly(e.target.checked))}
        />
      )}
      <section
        aria-label="What becomes of the lines"
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a part that scrolls must be reachable by keyboard
        tabIndex={0}
        className="max-h-96 overflow-auto"
      >
        <table aria-label="Mailboxes of the list" className="w-full text-sm">
          <thead>
            <tr className="border-line border-b text-start text-fg-muted">
              {["Line", "Address", "Size", "Password", ...(fetches ? ["Mail from"] : [])].map(
                (h) => (
                  <th key={h} scope="col" className="py-2 pe-4 text-start font-medium">
                    {h}
                  </th>
                ),
              )}
            </tr>
          </thead>
          <tbody>
            {shown.map((i) => (
              <Row
                key={i}
                n={i + 1 + (t.head ? 1 : 0)}
                line={lines[i] as Line}
                problem={problems.get(i)}
                fetches={fetches}
              />
            ))}
          </tbody>
        </table>
      </section>
      {lines.length > shown.length && (
        <p className="text-sm text-fg-muted">
          And {(lines.length - shown.length).toLocaleString("en")} more.
        </p>
      )}
      {!columns.includes("address") && (
        <Notice tone="warning">Say which column has the addresses.</Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {bad.length > 0 && columns.includes("address") && (
        <Notice tone="danger">
          {bad.length === 1 ? "A line has" : `${bad.length} lines have`} something wrong. Nothing is
          made until that is mended: change the list, or say what its columns are.
        </Notice>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="primary"
          busy={busy}
          disabled={here.size > 0 || !columns.includes("address")}
          onClick={() => void make()}
        >
          {lines.length === 1 ? "Make the mailbox" : `Make the ${lines.length} mailboxes`}
        </Button>
        <Button disabled={busy} onClick={onBack}>
          Change the list
        </Button>
        {!!at && (
          <p role="status" className="text-sm text-fg-muted">
            {at} of {lines.length} are made.
          </p>
        )}
      </div>
    </div>
  );
}

const problemsOf = (results: { problem: string }[], from: number) =>
  new Map(results.flatMap((r, i) => (r.problem ? [[from + i, r.problem] as const] : [])));

/** What another column stays, once one has become something: a list has each of them once. */
function without(was: Column, chosen: Column): Column {
  const sizes = ["size", "sizeInMB"];
  const same = was === chosen || (sizes.includes(was) && sizes.includes(chosen));
  return same ? "nothing" : was;
}

/** The first thing that stands in a column. Passwords are not shown. */
function sample(t: Table, i: number, c: Column): string {
  const first = t.rows.find((r) => r[i])?.[i];
  if (!first) return "It is empty.";
  return c === "password" || c === "oldPassword" ? "Not shown." : `Such as ${first.slice(0, 40)}`;
}

function Row({
  n,
  line: l,
  problem,
  fetches,
}: {
  n: number;
  line: Line;
  problem?: string;
  fetches: boolean;
}) {
  return (
    <tr className="border-line border-b align-top last:border-0">
      <td className="py-2 pe-4 text-fg-muted tabular-nums">{n}</td>
      <th scope="row" className="min-w-44 py-2 pe-4 text-start font-normal break-all">
        {l.address || "–"}
        {problem && <p className="text-danger-fg">{problem}</p>}
      </th>
      <td className="py-2 pe-4 whitespace-nowrap">
        {l.sizeBytes ? formatBytes(l.sizeBytes) : "the usual"}
      </td>
      <td className="py-2 pe-4">{l.password ? "from the list" : "a new one"}</td>
      {fetches && <td className="py-2 break-all">{l.fetchHost || "–"}</td>}
    </tr>
  );
}

/** Those that were made. Passwords of Innkeeper's are shown only now, as a file. */
function MadeList({ domain, made }: { domain: string; made: Made[] }) {
  const ours = made.filter((m) => m.password);
  const [saved, setSaved] = useState(0);
  return (
    <Notice
      tone={ours.length > saved ? "warning" : "success"}
      title={made.length === 1 ? "The mailbox is made" : `${made.length} mailboxes are made`}
    >
      {ours.length > 0 ? (
        <div className="flex flex-col gap-3">
          <p>
            {ours.length === 1 ? "One has a password" : `${ours.length} have passwords`} that we
            have made. Save them now: nobody sees them again. Give each person their own, and delete
            the file afterwards.
          </p>
          <div>
            <Button
              onClick={() => {
                const rows = ours.map((m) => [m.address, m.password]);
                saveFile(`passwords-${domain}.csv`, "text/csv", [
                  csvOf([["Address", "Password"], ...rows]),
                ]);
                setSaved(ours.length);
              }}
            >
              Save the passwords
            </Button>
          </div>
        </div>
      ) : (
        "They have the passwords of the list."
      )}
    </Notice>
  );
}
