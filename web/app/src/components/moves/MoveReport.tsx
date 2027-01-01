// SPDX-License-Identifier: AGPL-3.0-only

import { type MoveLine, MovePart, type MoveReport, MoveWord } from "@innkeeper/api";
import { Badge, Button, Card, Notice, OnLamp } from "@innkeeper/ui";
import { Download } from "lucide-react";
import { Fragment } from "react";
import { capital, inWords } from "../../lib/format.ts";
import {
  byPart,
  cameAlong,
  databaseTrouble,
  describeWord,
  mailboxWords,
  nameFiles,
} from "../../lib/moves.ts";
import { formatBytes } from "../../lib/nodes.ts";

/** What came of it, with what somebody has to look at first. */
export function Report({
  report: r,
  title,
  again = false,
  broke = false,
  from = "in the archive",
  onSave,
}: {
  report: MoveReport;
  title: string;
  /** It says what has changed. */
  again?: boolean;
  /** It broke off, so it does not say what is here. */
  broke?: boolean;
  /** Where the mail was before. */
  from?: string;
  onSave?: () => void;
}) {
  const broken = r.databases.filter((d) => databaseTrouble(d) !== "");
  const same = r.databases.filter((d) => d.same);
  const loaded = r.databases.length - broken.length - same.length;
  const changed = r.users.filter((u) => !u.found);
  const byHand = r.names.filter((n) => n.count === 0n);
  const settled = r.names.filter((n) => n.count > 0n);
  const filled = r.mailboxes.filter((m) => !m.problem);
  const lacking = r.mailboxes.filter((m) => m.problem);
  const messages = filled.reduce((n, m) => n + m.messages, 0n);
  const newMessages = filled.reduce((n, m) => n + m.newMessages, 0n);
  return (
    <Card
      title={title}
      actions={
        onSave && (
          <Button size="sm" onClick={onSave}>
            <Download aria-hidden size={14} />
            Save as a text
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-3">
        {again && r.files > 0n && (
          <p>
            Its files are as they were on the old server: {r.files.toLocaleString("en-GB")}{" "}
            {r.files === 1n ? "file" : "files"}, {formatBytes(r.bytes)}.
          </p>
        )}
        {!again && !broke && <p>{cameAlong(r)}</p>}
        {loaded > 0 && (
          <p>
            {again
              ? `${loaded === 1 ? "One database had" : `${loaded} databases had`} changed, and ${loaded === 1 ? "was" : "were"} loaded again.`
              : `${loaded === 1 ? "One database is" : `${loaded} databases are`} here whole.`}
          </p>
        )}
        {same.length > 0 && (
          <p>
            {same.length === 1 ? "One database is" : `${same.length} databases are`} as the last
            time.
          </p>
        )}
        {broken.length > 0 && (
          <Notice tone="warning" title="Look at these databases">
            <ul className="list-disc ps-5">
              {broken.map((d) => (
                <li key={`${d.engine}/${d.name}`} className="break-words">
                  <strong>{d.name}</strong>: {databaseTrouble(d)}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {changed.length > 0 && (
          <Notice tone="warning" title="These users of databases have new passwords">
            <p>
              Their old passwords are not known. Set one on the project's page, and enter it in the
              files that name them.
            </p>
            <ul className="mt-1 list-disc ps-5">
              {changed.map((u) => (
                <li key={u.name} className="break-words">
                  <strong>{u.name}</strong>
                  {u.files.length > 0 ? `: ${u.files.join(", ")}` : ": no file names it"}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {byHand.length > 0 && (
          <Notice tone="warning" title="Change these names in the settings of the sites">
            <p>
              Names of databases begin with the project's name. No file was found that has these
              with their password.
            </p>
            <ul className="mt-1 list-disc ps-5">
              {byHand.map((n) => (
                <li key={`${n.from}/${n.to}`} className="break-words">
                  <strong>{n.from}</strong> is <strong>{n.to}</strong> here
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {settled.length > 0 && (
          <details>
            <summary className="cursor-pointer font-medium">
              {settled.length === 1 ? "One name was" : `${settled.length} names were`} changed in
              the settings of the sites
            </summary>
            <ul className="mt-2 flex list-disc flex-col gap-1 ps-5">
              {settled.map((n) => (
                <li key={`${n.from}/${n.to}`} className="break-words">
                  {n.from} is {n.to} now, in {nameFiles(n)}
                </li>
              ))}
            </ul>
          </details>
        )}
        {filled.length > 0 && (
          <p>
            {filled.length === 1 ? "One mailbox has" : `${filled.length} mailboxes have`} what is{" "}
            {from}: {messages.toLocaleString("en-GB")} {messages === 1n ? "message" : "messages"}
            {again && `, of which ${newMessages.toLocaleString("en-GB")} came now`}.
          </p>
        )}
        {lacking.length > 0 && (
          <Notice tone="warning" title="Look at these mailboxes">
            <ul className="list-disc ps-5">
              {lacking.map((m) => (
                <li key={m.address} className="break-words">
                  <strong>{m.address}</strong>: {mailboxWords(m)}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {r.certificates.length > 0 && (
          <Notice tone="info" title="These certificates did not come along">
            <ul className="list-disc ps-5">
              {r.certificates.map((c) => (
                <li key={c.domain} className="break-words">
                  <strong>{c.domain}</strong>: {c.problem}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {r.rewritten > 0 && (
          <p>
            {r.rewritten === 1 ? "One .htaccess file has" : `${r.rewritten} .htaccess files have`}{" "}
            the home's new path.
          </p>
        )}
        {r.leftOut.length > 0 && (
          <details>
            <summary className="cursor-pointer font-medium">What was left out of the files</summary>
            <ul className="mt-2 flex list-disc flex-col gap-1 ps-5">
              {r.leftOut.map((l) => (
                <li key={l.reason} className="break-words">
                  {l.reason} {l.count.toLocaleString("en-GB")} {l.count === 1n ? "file" : "files"}
                  {l.examples.length > 0 && (
                    <span className="text-fg-muted">, such as {l.examples.join(", ")}</span>
                  )}
                </li>
              ))}
            </ul>
          </details>
        )}
      </div>
    </Card>
  );
}

/** What becomes of each part of the account. */
export function Lines({
  lines,
  leaveOut,
  onLeaveOut,
  folded = false,
}: {
  lines: MoveLine[];
  leaveOut: string[];
  onLeaveOut: ((names: string[]) => void) | undefined;
  /** Once it is here, that is no more the first thing to read. */
  folded?: boolean;
}) {
  const all = (
    <div className="flex flex-col gap-5">
      {byPart(lines).map((g) => (
        <section key={g.part} aria-label={g.part}>
          <h3 className="font-semibold">{g.part}</h3>
          <ul className="divide-y divide-line">
            {g.lines.map((l, i) => (
              <li
                // biome-ignore lint/suspicious/noArrayIndexKey: two lines can be about the same thing
                key={`${l.name}/${i}`}
                className="flex flex-col gap-1 py-2 sm:flex-row sm:items-start sm:gap-3"
              >
                <span className="shrink-0 sm:w-28">
                  <Badge tone={describeWord(l.word).tone}>{describeWord(l.word).label}</Badge>
                </span>{" "}
                <span className="min-w-0 flex-1 break-words">
                  <span className="font-medium">{l.name}</span>
                  {l.text && <span className="text-fg-muted"> {l.text}</span>}
                </span>{" "}
                {onLeaveOut && l.part === MovePart.SITES && l.word !== MoveWord.DECIDE && (
                  <LeaveOut line={l} leaveOut={leaveOut} onChange={onLeaveOut} />
                )}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
  const totals = [MoveWord.DECIDE, MoveWord.CHANGES, MoveWord.STAYS, MoveWord.COMES]
    .map((word) => ({ ...describeWord(word), n: lines.filter((l) => l.word === word).length }))
    .filter((t) => t.n > 0);
  return (
    <Card
      title="The list"
      description={
        <span className="flex flex-wrap gap-2">
          {totals.map((t) => (
            <Fragment key={t.label}>
              <Badge tone={t.tone}>
                {t.label}: {t.n}
              </Badge>{" "}
            </Fragment>
          ))}
        </span>
      }
    >
      {folded ? (
        <details>
          <summary className="cursor-pointer font-medium">
            {lines.length === 1 ? "One line" : `All ${lines.length} lines`}
          </summary>
          <div className="pt-4">{all}</div>
        </details>
      ) : (
        all
      )}
    </Card>
  );
}

/** What has to be decided before it can come, on the lamp. */
export function Undecided({
  lines,
  leaveOut,
  onLeaveOut,
}: {
  lines: MoveLine[];
  leaveOut: string[];
  onLeaveOut: (names: string[]) => void;
}) {
  const open = lines.filter((l) => l.word === MoveWord.DECIDE);
  if (open.length === 0) return null;
  return (
    <OnLamp
      title={
        open.length === 1
          ? "One thing has to be decided"
          : `${capital(inWords(open.length))} things have to be decided`
      }
    >
      <ul aria-label="To decide" className="rounded-lg bg-surface px-4 text-sm text-fg">
        {open.map((l, i) => (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: two lines can be about the same thing
            key={`${l.name}/${i}`}
            className="flex flex-wrap items-start justify-between gap-3 border-t border-line py-3 first:border-0"
          >
            <span className="min-w-0 flex-1 basis-64 break-words">
              <span className="font-medium">{l.name}</span>
              {l.text && <span className="text-fg-muted"> {l.text}</span>}
            </span>
            {l.part === MovePart.SITES && (
              <LeaveOut line={l} leaveOut={leaveOut} onChange={onLeaveOut} />
            )}
          </li>
        ))}
      </ul>
    </OnLamp>
  );
}

function LeaveOut({
  line: l,
  leaveOut,
  onChange,
}: {
  line: MoveLine;
  leaveOut: string[];
  onChange: (names: string[]) => void;
}) {
  const out = leaveOut.includes(l.name);
  if (l.word === MoveWord.STAYS && !out) return null;
  return (
    <Button
      size="sm"
      className="self-start"
      aria-label={out ? `Take it along: ${l.name}` : `Leave it out: ${l.name}`}
      onClick={() => onChange(out ? leaveOut.filter((n) => n !== l.name) : [...leaveOut, l.name])}
    >
      {out ? "Take it along" : "Leave it out"}
    </Button>
  );
}
