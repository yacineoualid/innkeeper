// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { createConnectQueryKey, useQuery, useTransport } from "@connectrpc/connect-query";
import { type Site, type WordPressChange, WordPressService } from "@innkeeper/api";
import {
  Button,
  Card,
  Checkbox,
  Dialog,
  DialogClose,
  EmptyState,
  Notice,
  Spinner,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { projectPath, siteParams } from "../../../lib/projects.ts";
import {
  changeGroups,
  changeName,
  changeText,
  isChosenFirst,
  listed,
  sinceText,
} from "../../../lib/siteCopies.ts";
import { isBusy } from "../../../lib/wordpress.ts";

const things = (n: number) => (n === 1 ? "one thing" : `${n} things`);

/** What was changed in a copy, and the way of it to the live site (ADR-0087, decisions 11 to 15). */
export function CopyChanges({ site, canManage }: { site: Site; canManage: boolean }) {
  const live = site.copy?.ofSiteName ?? "";
  const { data, error, isFetching, refetch } = useQuery(
    WordPressService.method.compareWordPressCopy,
    { siteId: site.id },
    {
      enabled: !!site.copy?.ofSiteId && !!site.copy.madeAt,
      // It reads two whole sites, so not at every return to the tab. And what was there a while ago says little.
      staleTime: 60_000,
      gcTime: 0,
      refetchOnWindowFocus: false,
      retry: (count, e) => isBusy(e) && count < 10,
      retryDelay: 2_000,
    },
  );
  const again = (
    <Button busy={isFetching} onClick={() => void refetch()}>
      Look again
    </Button>
  );
  if (!site.copy?.ofSiteId) {
    return <Notice tone="warning">{live} is gone, so nothing can go there any more.</Notice>;
  }
  if (!site.copy.madeAt) return <Notice tone="info">The copy is still being made.</Notice>;
  if (error && !isFetching) {
    return (
      <Card title="The two could not be compared" actions={again}>
        <p>{errorMessage(error)}</p>
      </Card>
    );
  }
  if (!data || isFetching) {
    return (
      <p role="status" className="flex items-center gap-2 text-fg-muted">
        <Spinner size={16} />
        Comparing the copy with {live}. This can take half a minute…
      </p>
    );
  }
  const since = sinceText(data.since);
  return (
    <>
      <p className="max-w-prose text-sm">
        {since
          ? `Since the copy was made, ${live} has got ${since}. All of that stays as it is.`
          : `Nothing new has come to ${live} since the copy was made.`}
      </p>
      {data.changes.length === 0 ? (
        <Card title="What was changed" actions={again}>
          <EmptyState title="Nothing was changed in the copy yet">
            Edit it in WordPress, update something in it, or put another theme on. Then come back
            here.
          </EmptyState>
        </Card>
      ) : (
        <Choose
          // Chosen anew for another list.
          key={data.changes.map((c) => c.id).join("\n")}
          site={site}
          live={live}
          changes={data.changes}
          canManage={canManage}
          again={again}
        />
      )}
      {data.more > 0 && (
        <Notice tone="info">
          There are {data.more} more, which come to the list once these are brought.
        </Notice>
      )}
      {data.skipped.length > 0 && (
        <Notice tone="info">
          An update has given these tables another form, so they were not compared:{" "}
          {listed(data.skipped)}.
        </Notice>
      )}
    </>
  );
}

function Choose({
  site,
  live,
  changes,
  canManage,
  again,
}: {
  site: Site;
  live: string;
  changes: WordPressChange[];
  canManage: boolean;
  again: ReactNode;
}) {
  const transport = useTransport();
  const client = createClient(WordPressService, transport);
  const queries = useQueryClient();
  const navigate = useNavigate();
  const [chosen, setChosen] = useState<ReadonlySet<string>>(
    () => new Set(changes.filter(isChosenFirst).map((c) => c.id)),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const bring = changes.filter((c) => chosen.has(c.id));
  const over = bring.filter((c) => c.liveChanged);
  const groups = changeGroups
    .map((g) => ({
      ...g,
      changes: changes.filter((c) => (g.kinds as readonly number[]).includes(c.kind)),
    }))
    .filter((g) => g.changes.length > 0);

  async function go() {
    setBusy(true);
    setError(undefined);
    try {
      await client.bringWordPressCopy({
        siteId: site.id,
        changeIds: bring.map((c) => c.id),
        overwriteIds: over.map((c) => c.id),
      });
      // Its page says how far it is, and has the way back: not what it knew from before.
      const of = {
        input: { siteId: site.copy?.ofSiteId ?? "" },
        transport,
        cardinality: "finite",
      } as const;
      const { readWordPressJob, readWordPress } = WordPressService.method;
      queries.removeQueries({
        queryKey: createConnectQueryKey({ schema: readWordPressJob, ...of }),
      });
      queries.removeQueries({ queryKey: createConnectQueryKey({ schema: readWordPress, ...of }) });
      await navigate({
        to: projectPath,
        params: siteParams({ projectId: site.projectId, name: live }),
      });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <>
      {groups.map((g, i) => (
        <Card
          key={g.title}
          title={g.title}
          description={"hint" in g ? g.hint : undefined}
          actions={i === 0 && again}
        >
          <ul className="divide-y divide-line border-y border-line">
            {g.changes.map((c) => (
              <li key={c.id} className="flex flex-col gap-1 py-2.5">
                <Checkbox
                  label={changeName(c)}
                  aside={changeText(c)}
                  hint={
                    c.liveChanged
                      ? `It was changed on ${live}, too. What was changed there is lost if you bring this.`
                      : undefined
                  }
                  checked={chosen.has(c.id)}
                  disabled={!canManage || busy}
                  onChange={(e) => {
                    const next = new Set(chosen);
                    if (e.target.checked) next.add(c.id);
                    else next.delete(c.id);
                    setChosen(next);
                  }}
                />
                {c.names.length > 0 && <Names change={c} />}
              </li>
            ))}
          </ul>
        </Card>
      ))}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Dialog
            title={`Bring ${things(bring.length)} to ${live}?`}
            description={`${live} is what your visitors see.`}
            trigger={
              <Button variant="primary" size="md" busy={busy} disabled={bring.length === 0}>
                {bring.length === 0
                  ? "Choose what to bring"
                  : `Bring ${things(bring.length)} to ${live}`}
              </Button>
            }
            footer={
              <>
                <DialogClose asChild>
                  <Button>Cancel</Button>
                </DialogClose>
                <DialogClose asChild>
                  <Button variant="primary" onClick={() => void go()}>
                    Bring {bring.length === 1 ? "it" : "them"}
                  </Button>
                </DialogClose>
              </>
            }
          >
            <div className="flex flex-col gap-3">
              <p>
                {live} is kept as it is now, for 7 days. If its first page does not work afterwards,
                that comes back by itself. For some seconds, visitors read that the site is back in
                a moment.
              </p>
              {over.length > 0 && (
                <Notice tone="warning" title="This was changed on both sides">
                  What was changed on {live} is lost: {listed(over.map(changeName))}.
                </Notice>
              )}
            </div>
          </Dialog>
          <p className="text-sm text-fg-muted">The copy stays as it is.</p>
        </div>
      )}
    </>
  );
}

/** Which files or settings it is, for whoever wants to know. */
function Names({ change }: { change: WordPressChange }) {
  const settings = change.count > 0 && !change.names[0]?.includes("/");
  return (
    <details className="ms-6 text-xs text-fg-muted">
      <summary className="w-fit cursor-pointer underline underline-offset-4">
        {settings ? "Which settings" : "Which files"}
      </summary>
      <ul className="mt-1 flex flex-col gap-0.5 font-mono [overflow-wrap:anywhere]">
        {change.names.map((n) => (
          <li key={n}>{n}</li>
        ))}
        {change.count > change.names.length && (
          <li className="font-sans">and {change.count - change.names.length} more</li>
        )}
      </ul>
    </details>
  );
}
