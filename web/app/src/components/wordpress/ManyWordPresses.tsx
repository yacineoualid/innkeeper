// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { WordPressHoleGrade, WordPressService, type WordPressSite } from "@innkeeper/api";
import {
  Badge,
  type BadgeTone,
  Button,
  Card,
  EmptyState,
  Field,
  Notice,
  Spinner,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Globe } from "lucide-react";
import { useDeferredValue, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { atWhen } from "../../lib/glance.ts";
import { gradeText, partsOf, whatCloses, worstText } from "../../lib/holes.ts";
import { projectPath } from "../../lib/projects.ts";
import { Tick, TickAll } from "../domains/Chosen.tsx";

const tones: Record<WordPressHoleGrade, BadgeTone> = {
  [WordPressHoleGrade.UNSPECIFIED]: "neutral",
  [WordPressHoleGrade.BETTER]: "neutral",
  [WordPressHoleGrade.SOON]: "warning",
  [WordPressHoleGrade.NOW]: "danger",
};

const goesOn = (s: WordPressSite) => s.waits || s.updating;

/**
 * All WordPress sites that somebody sees, those with the worst holes first, and one click that updates
 * as many of them as they tick, one after the other (ADR-0089, decisions 17 and 18).
 */
export function ManyWordPresses({ resellerId = "" }: { resellerId?: string }) {
  const client = createClient(WordPressService, useTransport());
  const [words, setWords] = useState("");
  const search = useDeferredValue(words.trim());
  const { data, error, isPending, refetch } = useQuery(
    WordPressService.method.listWordPresses,
    { resellerId, search },
    {
      placeholderData: keepPreviousData,
      refetchInterval: (q) => (q.state.data?.sites.some(goesOn) ? 5_000 : false),
    },
  );
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const sites = data?.sites ?? [];
  const can = sites.filter((s) => s.canChange && s.updates > 0 && !goesOn(s));
  const wanted = can.filter((s) => chosen.has(s.siteId)).map((s) => s.siteId);
  const goes = sites.filter(goesOn).length;

  async function update() {
    setBusy(true);
    setProblem(undefined);
    try {
      await client.updateWordPresses({ siteIds: wanted });
      setChosen(new Set());
      await refetch();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (error && !data) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (sites.length === 0 && search === "")
    return (
      <EmptyState icon={<Globe size={28} />} title="No WordPress sites yet">
        A new one is here after the next night, or as soon as somebody opens its page.
      </EmptyState>
    );
  return (
    <Card
      title={sites.length === data?.total ? "Sites" : `The first ${sites.length} of ${data?.total}`}
    >
      <div className="flex flex-col gap-4">
        <Field
          label="Search"
          type="search"
          hint="By the site, the project, or a plugin or theme: then you see who has it, and in which version."
          autoComplete="off"
          value={words}
          onChange={(e) => setWords(e.target.value)}
        />
        {problem && <Notice tone="danger">{problem}</Notice>}
        {goes > 0 && (
          <p role="status" className="flex items-center gap-2 text-fg-muted">
            <Spinner size={14} />
            {goes === 1
              ? "One site is being updated."
              : `${goes} sites are being updated, one after the other on each server.`}
          </p>
        )}
        {can.length > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <TickAll ids={can.map((s) => s.siteId)} chosen={chosen} onChoose={setChosen} />
            <Button busy={busy} disabled={wanted.length === 0} onClick={() => void update()}>
              {wanted.length < 2 ? "Update what is chosen" : `Update ${wanted.length} sites`}
            </Button>
          </div>
        )}
        {sites.length === 0 ? (
          <p className="text-fg-muted">
            No site is like that, and none has a plugin or a theme of that name.
          </p>
        ) : (
          <ul aria-label="WordPress sites" className="divide-y divide-line border-t border-line">
            {sites.map((s) => (
              <Row
                key={s.siteId}
                site={s}
                search={search}
                chosen={chosen}
                onChoose={setChosen}
                ticks={can.length > 0}
              />
            ))}
          </ul>
        )}
        {can.length > 0 && (
          <p className="text-xs text-fg-muted">
            Each site's updates are tried on a copy first. What makes a page worse stays out.
          </p>
        )}
      </div>
    </Card>
  );
}

function Row({
  site: s,
  search,
  ticks,
  chosen,
  onChoose,
}: {
  site: WordPressSite;
  search: string;
  ticks: boolean;
  chosen: ReadonlySet<string>;
  onChoose: (ids: ReadonlySet<string>) => void;
}) {
  const [worst] = partsOf(s.parts);
  // Who searches for a plugin wants to see that one, in whatever version it is.
  const has = (text: string) => text.toLowerCase().includes(search.toLowerCase());
  const found = search === "" ? [] : s.parts.filter((p) => has(p.title) || has(p.name));
  return (
    <li className="flex items-start gap-3 py-3">
      {ticks && (
        <Tick
          label={`Choose ${s.site} in ${s.project}`}
          id={s.siteId}
          chosen={chosen}
          onChoose={onChoose}
          disabled={!s.canChange || s.updates === 0 || goesOn(s)}
        />
      )}
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-baseline justify-between gap-x-4">
          <Link
            to={projectPath}
            params={{ projectId: s.projectId, section: "sites", item: s.site }}
            className="font-medium break-all underline-offset-4 hover:underline"
          >
            {s.site}
          </Link>
          <span className="text-fg-muted">
            {s.waits
              ? "Waits for its turn"
              : s.updating
                ? "Is being updated"
                : s.updates === 0
                  ? "Up to date"
                  : s.updates === 1
                    ? "One update"
                    : `${s.updates} updates`}
          </span>
        </p>
        <p className="text-xs break-words text-fg-muted">
          {s.project}, WordPress {s.version}, read {s.readAt && atWhen(timestampDate(s.readAt))}
        </p>
        {worst && (
          <div className="mt-1.5 flex flex-col items-start gap-1">
            <Badge tone={tones[s.grade]}>{gradeText[s.grade]}</Badge>
            <p className="break-words">
              {worst.title} {worst.version}: {worstText(worst.holes)} {whatCloses(worst)}
            </p>
          </div>
        )}
        {found.length > 0 && (
          <p className="mt-1 break-words text-fg-muted">
            {found
              .map(
                (p) =>
                  `${p.title} ${p.version}${p.newVersion ? `, and ${p.newVersion} is there` : ""}${p.off ? ", turned off" : ""}`,
              )
              .join("; ")}
          </p>
        )}
      </div>
    </li>
  );
}
