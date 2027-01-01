// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type ComparedMailbox,
  type ComparedPage,
  type ComparedSite,
  ComparisonState,
  ComparisonWord,
  type GetMoveResponse,
  type Move,
  MoveService,
  type PageSide,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Heading,
  lampButton,
  Notice,
  needButton,
  OnLamp,
  Spinner,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";
import {
  canCompare,
  compares,
  comparisonProgress,
  describeComparison,
  mailboxCompared,
  otherMailboxes,
  pageWords,
  sideWords,
  worseHere,
  worsePages,
  worseWords,
} from "../../lib/comparisons.ts";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";

/** The word for a project beside others; nothing before it was compared. */
export function ComparisonBadge({ move: m }: { move: Move }) {
  const c = m.comparison;
  if (!c || c.word === ComparisonWord.UNSPECIFIED) return null;
  if (c.word === ComparisonWord.WORSE && c.acceptedAt) {
    return <Badge tone="neutral">Worse here, accepted</Badge>;
  }
  const { label, tone } = describeComparison(c.word);
  return <Badge tone={tone}>{label}</Badge>;
}

/** How a project's sites and mailboxes compare with those on the old server (ADR-0064). */
export function ComparisonCard({
  id,
  data,
  onChange,
}: {
  id: string;
  data: GetMoveResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MoveService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const m = data.move as Move;
  const c = m.comparison;
  if (!c && !canCompare(m)) return null;
  const known = c !== undefined && c.word !== ComparisonWord.UNSPECIFIED;
  return (
    <Card
      title="The old server and this one"
      description={
        m.switch?.here
          ? "How they compared before the switch."
          : "Innkeeper opens the first page of each site and some that it links to, on both servers, and counts the messages in each mailbox. It changes nothing."
      }
      actions={
        // On the lamp, there is the same button.
        m.switch?.here || worseHere(m) ? undefined : (
          <Button
            size="sm"
            disabled={!canCompare(m)}
            busy={busy === "compare"}
            onClick={() => run("compare", () => client.compareMoves({ ids: [id] }))}
          >
            {known ? "Compare again" : "Compare them"}
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{error}</Notice>}
        {c && compares(c) && (
          <div role="status" className="flex items-start gap-3">
            <Spinner />
            <p>{comparisonProgress(c)}</p>
          </div>
        )}
        {c?.state === ComparisonState.FAILED && (
          <Notice tone="danger" title="They could not be compared">
            {c.problem}
          </Notice>
        )}
        {known && (
          <p className="flex flex-wrap items-center gap-2">
            <ComparisonBadge move={m} />{" "}
            <span className="text-fg-muted">
              as of {formatTime(c.endedAt)}
              {c.acceptedAt &&
                `. ${c.acceptedBy || "Somebody"} said on ${formatTime(c.acceptedAt)} that it is all right.`}
            </span>
          </p>
        )}
        <ComparedSites sites={data.comparedSites} />
        {data.mailProblem ? (
          <Notice tone="warning" title="The mailboxes could not be compared">
            {data.mailProblem}
          </Notice>
        ) : (
          data.comparedMailboxes.length > 0 && <Mailboxes boxes={data.comparedMailboxes} />
        )}
      </div>
    </Card>
  );
}

/** What is worse here than on the old server, on the lamp, until somebody says that it is good enough. */
export function WorseHere({
  id,
  data,
  onChange,
}: {
  id: string;
  data: GetMoveResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MoveService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const m = data.move as Move;
  if (!worseHere(m)) return null;
  const pages = worsePages(data.comparedSites);
  const boxes = otherMailboxes(data.comparedMailboxes);
  const more = pages.length - mostWorse;
  const row =
    "flex flex-wrap items-baseline gap-x-4 gap-y-0.5 border-t border-on-lamp/20 py-2.5 first:border-0";
  return (
    <OnLamp title={worseWords(data)}>
      <ul aria-label="What is worse here" className="rounded-lg bg-white/35 px-4 text-sm">
        {pages.slice(0, mostWorse).map(({ host, page: p }) => (
          <li key={`${host}${p.path}`} className={row}>
            <span className="min-w-32 font-semibold [overflow-wrap:anywhere]">
              {host}
              {p.path === "/" ? "" : p.path}
            </span>{" "}
            <span className="min-w-0 flex-1 basis-64 [overflow-wrap:anywhere]">
              {pageWords(p).join(" ")}
            </span>
          </li>
        ))}
        {more > 0 && <li className={row}>And {more} more, below.</li>}
        {boxes.slice(0, mostWorse).map((b) => (
          <li key={b.address} className={row}>
            <span className="min-w-32 font-semibold [overflow-wrap:anywhere]">{b.address}</span>
            <span className="min-w-0 flex-1 basis-64 [overflow-wrap:anywhere]">
              {mailboxCompared(b)}
            </span>
          </li>
        ))}
        {pages.length + boxes.length === 0 && <li className={row}>Look at it below.</li>}
      </ul>
      <div className="flex flex-wrap gap-2.5">
        <button
          type="button"
          className={needButton}
          disabled={busy !== ""}
          onClick={() => void run("accept", () => client.acceptComparison({ id }))}
        >
          It is good enough
        </button>
        <Link
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId: m.projectId, section: undefined }}
          className={lampButton}
        >
          Look at it as a visitor
        </Link>
        <button
          type="button"
          className={lampButton}
          disabled={busy !== "" || !canCompare(m)}
          onClick={() => void run("compare", () => client.compareMoves({ ids: [id] }))}
        >
          Compare again
        </button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </OnLamp>
  );
}

/** So many stand on the lamp; the others are in the list below. */
const mostWorse = 4;

/** Each site with the pages that are not the same on both servers. */
export function ComparedSites({ sites }: { sites: ComparedSite[] }) {
  if (sites.length === 0) return null;
  return (
    <ul aria-label="Sites on both servers" className="divide-y divide-line">
      {sites.map((s) => (
        <Site key={s.host} site={s} />
      ))}
    </ul>
  );
}

function Site({ site: s }: { site: ComparedSite }) {
  const { label, tone } = describeComparison(s.word);
  const odd = s.pages.filter((p) => p.word !== ComparisonWord.SAME);
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-medium break-all">{s.host}</span> <Badge tone={tone}>{label}</Badge>{" "}
        <a
          href={`https://${s.host}/`}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 underline underline-offset-4"
        >
          What visitors see now
          <ExternalLink aria-hidden size={14} />
        </a>
      </div>
      <p className="text-xs text-fg-muted">
        {s.pages.length === 1 ? "One page" : `${s.pages.length} pages`}
        {odd.length > 0 ? `, ${s.pages.length === 1 ? "" : `${odd.length} `}not the same` : ""}
        {s.noCertificate &&
          " · There is no certificate here yet. The server gets one when the domain leads here."}
      </p>
      {odd.map((p) => (
        <Page key={p.path} page={p} />
      ))}
    </li>
  );
}

function Page({ page: p }: { page: ComparedPage }) {
  const { label, tone } = describeComparison(p.word);
  return (
    <details className="rounded-md border border-line px-3 py-2">
      <summary className="cursor-pointer">
        <span className="font-medium break-all">{p.path === "/" ? "First page" : p.path}</span>{" "}
        <Badge tone={tone}>{label}</Badge>{" "}
        <span className="break-words text-fg-muted">{pageWords(p).join(" ")}</span>
      </summary>
      <div className="mt-3 grid gap-4 sm:grid-cols-2">
        <Side name="The old server" side={p.old} />
        <Side name="This server" side={p.here} />
      </div>
      {p.missing.length > 0 && (
        <div className="mt-3">
          <p className="font-medium">Missing here</p>
          <ul className="list-disc ps-5">
            {p.missing.map((f) => (
              <li key={f} className="break-all">
                {f}
              </li>
            ))}
            {p.missingMore > 0 && <li>and {p.missingMore} more</li>}
          </ul>
        </div>
      )}
    </details>
  );
}

function Side({ name, side: s }: { name: string; side: PageSide | undefined }) {
  return (
    <section aria-label={name} className="min-w-0">
      <Heading className="font-semibold">{name}</Heading>
      <p className="break-words text-fg-muted">{sideWords(s)}</p>
      {s?.title && <p className="break-words">Title: {s.title}</p>}
      {s && s.php.length > 0 && <Lines title="PHP says" lines={s.php} />}
      {s && s.only.length > 0 && <Lines title="Only on this side, such as" lines={s.only} />}
    </section>
  );
}

function Lines({ title, lines }: { title: string; lines: string[] }) {
  return (
    <div className="mt-2">
      <p className="text-xs text-fg-muted">{title}</p>
      <ul className="flex flex-col gap-1">
        {lines.map((l, i) => (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: two lines can be the same
            key={`${l}/${i}`}
            className="border-s-2 border-line ps-2 break-words"
          >
            {l}
          </li>
        ))}
      </ul>
    </div>
  );
}

function Mailboxes({ boxes }: { boxes: ComparedMailbox[] }) {
  const other = otherMailboxes(boxes);
  if (other.length === 0) {
    return (
      <p>
        {boxes.length === 1 ? "Its mailbox has" : `Its ${boxes.length} mailboxes have`} as many
        messages here as there.
      </p>
    );
  }
  return (
    <div>
      <p>
        {other.length === 1 ? "One mailbox does" : `${other.length} mailboxes do`} not have the same
        number of messages. If mail came or was deleted since, fetch what has changed.
      </p>
      <ul className="mt-1 list-disc ps-5">
        {other.map((b) => (
          <li key={b.address} className="break-words">
            <strong>{b.address}</strong>: {mailboxCompared(b)}
          </li>
        ))}
      </ul>
    </div>
  );
}
