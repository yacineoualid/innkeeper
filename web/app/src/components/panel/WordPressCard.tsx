// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { createConnectQueryKey, useQuery, useTransport } from "@connectrpc/connect-query";
import { type Site, type WordPress, type WordPressJob, WordPressService } from "@innkeeper/api";
import { Button, Checkbox, Dialog, DialogClose, Notice, SelectField, Spinner } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowUp, ExternalLink } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { projectPath, siteParams } from "../../lib/projects.ts";
import { serverHasSite } from "../../lib/sites.ts";
import { openInNewTab } from "../../lib/tabs.ts";
import { heldIn, madeByTry, madeIn, triedIsNews, tryRuns, updateIdOf } from "../../lib/tried.ts";
import {
  canUndo,
  describeJob,
  isBusy,
  isNews,
  jobRuns,
  signInAddress,
  type Update,
  updateRequest,
  wordPressUpdates,
} from "../../lib/wordpress.ts";
import { type ClosesHoles, OtherHoles, WorstHoles } from "../wordpress/SiteHoles.tsx";
import { TriedLast, TryGoesOn } from "./copies/Tried.tsx";
import { LastOutput } from "./LastOutput.tsx";

/**
 * A PHP site's WordPress, if it has one (ADR-0027, decisions 6 to 8): its
 * version and updates, signing in to it, and what changes it. The site's
 * server is asked when the card opens; what the site says is shown as text.
 */
export function WordPressCard({ site, canManage }: { site: Site; canManage: boolean }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const client = createClient(WordPressService, transport);
  const known = serverHasSite(site);
  const last = useQuery(
    WordPressService.method.readWordPressJob,
    { siteId: site.id },
    {
      enabled: known,
      retry: false,
      refetchInterval: (query) => (jobRuns(query.state.data?.job) ? 2_000 : false),
    },
  );
  const running = jobRuns(last.data?.job);
  const read = useQuery(
    WordPressService.method.readWordPress,
    { siteId: site.id },
    {
      // Not while it changes: half of it may be there.
      enabled: last.isSuccess && !running,
      // Reading it runs the site's code, so not at every return to the tab.
      staleTime: 5 * 60_000,
      refetchOnWindowFocus: false,
      retry: (count, error) => isBusy(error) && count < 30,
      retryDelay: 2_000,
      refetchInterval: (query) => (query.state.data?.preparing ? 3_000 : false),
    },
  );
  // Updates that are tried on a copy first (ADR-0088). In a copy itself, one tries things by hand.
  const tried = useQuery(
    WordPressService.method.readWordPressTry,
    { siteId: site.id },
    {
      enabled: known && !site.copy,
      retry: false,
      refetchInterval: (query) => (tryRuns(query.state.data?.last) ? 3_000 : false),
    },
  );
  const trying = tryRuns(tried.data?.last);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // The job that this browser saw going on, whose end is news.
  const [followed, setFollowed] = useState(false);

  const { refetch } = read;
  const { refetch: refetchJob } = last;
  const was = useRef(running);
  const wasTrying = useRef(trying);
  useEffect(() => {
    if (running) setFollowed(true);
    if (was.current && !running) void refetch();
    was.current = running;
  }, [running, refetch]);
  useEffect(() => {
    // What was good is on the site now.
    if (wasTrying.current && !trying) void refetchJob().then(() => refetch());
    wasTrying.current = trying;
  }, [trying, refetch, refetchJob]);

  /** Runs a request; false if it failed, with the error shown. */
  async function run(action: () => Promise<unknown>): Promise<boolean> {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function change(action: () => Promise<unknown>) {
    if (await run(action)) await last.refetch();
  }

  async function tryFirst(req: ReturnType<typeof updateRequest>) {
    if (await run(() => client.tryWordPressUpdates({ siteId: site.id, ...req })))
      await tried.refetch();
  }

  const problem = last.error ?? (running || trying ? null : read.error);
  const wp = read.data?.wordpress;
  const job = last.data?.job;
  // Nothing to say of a site that has no WordPress and never had one here.
  if (!known || (read.isSuccess && !wp && !read.data.preparing && !running)) return null;
  if (!wp && !running && !trying && !problem) {
    return (
      <p className="flex items-center gap-2 text-sm text-fg-muted">
        <Spinner size={14} />
        {read.data?.preparing
          ? "The server gets ready to look after WordPress. This takes a minute, once."
          : "Asking the site for its WordPress…"}
      </p>
    );
  }
  if (problem && !wp) {
    return (
      <div className="flex flex-wrap items-center gap-3 text-sm text-fg-muted">
        <p>WordPress could not be read. {errorMessage(problem)}</p>
        <Button
          aria-label={`Try again to read the WordPress of ${site.name}`}
          busy={last.isFetching || read.isFetching}
          onClick={() => void (last.error ? last.refetch() : read.refetch())}
        >
          Try again
        </Button>
      </div>
    );
  }

  const lastTry = tried.data?.last;
  const updates = wp && !wp.error ? wordPressUpdates(wp) : [];
  const n = updates.length;
  const title =
    !wp || running
      ? `WordPress ${wp?.version ?? ""}`.trim()
      : wp.error
        ? "WordPress does not run"
        : n === 0
          ? `WordPress ${wp.version} is up to date`
          : n === 1
            ? "An update is there"
            : `${n} updates are there`;
  const check = wp && (
    <Button
      busy={busy || read.isFetching}
      disabled={running}
      aria-label={`Check for updates of ${site.name}`}
      onClick={() =>
        void run(async () => {
          const now = await client.readWordPress({ siteId: site.id, refresh: true });
          queries.setQueryData(
            createConnectQueryKey({
              schema: WordPressService.method.readWordPress,
              input: { siteId: site.id },
              transport,
              cardinality: "finite",
            }),
            now,
          );
        })
      }
    >
      Check for updates
    </Button>
  );
  // A hole is closed by the update of that part alone, tried on a copy first like any other.
  const closes: ClosesHoles | undefined =
    canManage && !site.copy
      ? {
          busy,
          onUpdate: (p) => {
            const only = updateRequest(updates.filter((u) => u.id === p.id));
            void (tried.isSuccess
              ? tryFirst(only)
              : change(() => client.updateWordPress({ siteId: site.id, ...only })));
          },
          onTurnOff: (p) =>
            void change(() =>
              client.turnOffWordPressPlugins({ siteId: site.id, plugins: [p.name] }),
            ),
        }
      : undefined;
  return (
    <section
      aria-label={`WordPress of ${site.name}`}
      className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5 text-sm sm:p-6"
    >
      {wp && !wp.error && !running && !trying && <WorstHoles site={site} wp={wp} act={closes} />}
      {trying && tried.data?.last ? (
        <TryGoesOn
          site={site}
          last={tried.data.last}
          canManage={canManage}
          busy={busy}
          onStop={() =>
            void run(async () => {
              await client.stopWordPressTry({ siteId: site.id });
              await tried.refetch();
            })
          }
        />
      ) : wp && !running && n > 0 && canManage ? (
        <Updates
          key={updates.map((u) => u.id).join(" ")}
          site={site}
          title={title}
          version={wp.version}
          updates={updates}
          busy={busy}
          check={check}
          held={lastTry && !lastTry.settled ? heldIn(lastTry).map(updateIdOf) : []}
          onUpdate={(req) =>
            void change(async () => {
              await client.updateWordPress({ siteId: site.id, ...req });
              await tried.refetch();
            })
          }
          onTry={tried.isSuccess ? (req) => void tryFirst(req) : undefined}
        />
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-lg font-semibold">{title}</h2>
          {check}
        </div>
      )}

      {wp && !wp.error && !running && !trying && <OtherHoles site={site} wp={wp} act={closes} />}

      {!trying && lastTry && triedIsNews(tried.data) && (
        <TriedLast site={site} last={lastTry}>
          {canManage && !tried.data?.care?.atNight && madeIn(lastTry).length > 0 && (
            <p>
              This can also go by itself, at night.{" "}
              <Link
                to={projectPath}
                params={siteParams(site, "updates")}
                className="underline underline-offset-4"
              >
                How that goes
              </Link>
            </p>
          )}
        </TriedLast>
      )}
      {/* While updates are tried, the steps above say it. What a try has made is told there, too. */}
      {job && !trying && !madeByTry(job, lastTry) && (running || followed || isNews(job)) && (
        <JobState job={job} />
      )}
      {wp?.error && !running && (
        <Notice tone="danger" title="The site's own code does not run">
          <span className="break-words">{wp.error}</span>
        </Notice>
      )}
      {wp?.moveTo && !running && (
        <Notice
          tone="warning"
          title={`WordPress lives at ${wp.home}`}
          action={
            canManage && (
              <Button
                busy={busy}
                onClick={() =>
                  void change(() => client.moveWordPress({ siteId: site.id, to: wp.moveTo }))
                }
              >
                Move it to {host(wp.moveTo)}
              </Button>
            )
          }
        >
          Visitors of {host(wp.moveTo)} are sent there. Moving it changes its address and the links
          in its content. The server makes a copy first.
        </Notice>
      )}
      {canManage && canUndo(last.data) && !running && !trying && (
        <Undo
          site={site}
          madeAt={formatTime(last.data?.copyMadeAt)}
          busy={busy}
          onUndo={() => void change(() => client.undoWordPressUpdate({ siteId: site.id }))}
        />
      )}
      {/* The button above the page signs in, too, once it is known that this is a WordPress. */}
      {canManage && wp && !running && (wp.administrators.length > 1 || !site.wordpress) && (
        <SignIn site={site} administrators={wp.administrators} />
      )}
      {(error || problem) && (
        <Notice tone="danger">{error ?? (problem && errorMessage(problem))}</Notice>
      )}
    </section>
  );
}

const host = (url: string) => url.replace(/^https?:\/\//, "");

function JobState({ job }: { job: WordPressJob }) {
  const { tone, title, text } = describeJob(job);
  const running = jobRuns(job);
  // One that failed at once has nothing more to say than why.
  const lines = job.lines.filter((l) => l !== job.message);
  return (
    <div className="flex flex-col gap-2">
      <Notice tone={tone} title={title}>
        <span className="flex items-center gap-2 break-words">
          {running && <Spinner size={16} />}
          {text}
        </span>
      </Notice>
      {(running || tone !== "success") && <LastOutput lines={lines} caption="What it did" />}
    </div>
  );
}

/** Signs this browser in to WordPress in a new tab, with a ticket that works once. */
function SignIn({
  site,
  administrators,
}: {
  site: Site;
  administrators: WordPress["administrators"];
}) {
  const transport = useTransport();
  const [chosen, setChosen] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // Where the dashboard waits when the browser blocked the new tab.
  const [blocked, setBlocked] = useState<string>();
  const login = administrators.find((a) => a.login === chosen)?.login ?? administrators[0]?.login;
  const signIn = administrators.length > 1 ? "Sign in" : `Sign in as ${login}`;
  if (login === undefined) return null;

  async function open() {
    setBusy(true);
    setError(undefined);
    setBlocked(undefined);
    try {
      setBlocked(
        await openInNewTab(async () =>
          signInAddress(
            await createClient(WordPressService, transport).signInToWordPress({
              siteId: site.id,
              login: login ?? "",
            }),
          ),
        ),
      );
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-end gap-3">
        {administrators.length > 1 && (
          <SelectField label="Sign in as" value={login} onChange={(e) => setChosen(e.target.value)}>
            {administrators.map((a) => (
              <option key={a.login} value={a.login}>
                {a.displayName && a.displayName !== a.login
                  ? `${a.displayName} (${a.login})`
                  : a.login}
              </option>
            ))}
          </SelectField>
        )}
        <Button busy={busy} aria-label={`${signIn} to ${site.name}`} onClick={() => void open()}>
          <ExternalLink aria-hidden size={14} />
          {signIn}
        </Button>
      </div>
      {blocked && (
        <Notice tone="info">
          Your browser blocked the new tab. Within a minute,{" "}
          <a
            href={blocked}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium text-primary-fg underline underline-offset-2"
            onClick={() => setBlocked(undefined)}
          >
            sign in here
          </a>
          .
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** The updates, with one button for all of them. Whoever wants only some can choose. */
function Updates({
  site,
  title,
  version,
  updates,
  busy,
  check,
  held,
  onUpdate,
  onTry,
}: {
  site: Site;
  title: string;
  /** Of WordPress itself, which may be the newest while something in it is not. */
  version: string;
  updates: Update[];
  busy: boolean;
  check: ReactNode;
  /** Those that made something worse when they were tried. Nobody wants them by accident. */
  held: readonly string[];
  onUpdate: (req: ReturnType<typeof updateRequest>) => void;
  /** Tries them on a copy first; not set where that cannot be. */
  onTry?: (req: ReturnType<typeof updateRequest>) => void;
}) {
  const [choosing, setChoosing] = useState(held.length > 0);
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set(held));
  const chosen = updates.filter((u) => !left.has(u.id));
  const some = chosen.length < updates.length;
  const update =
    some && chosen.length > 0
      ? `Update ${chosen.length} chosen`
      : updates.length > 1
        ? "Update all"
        : "Update";
  // Translations alone break nothing.
  const first = chosen.some((u) => u.id !== "translations") ? onTry : undefined;
  return (
    <>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        <ArrowUp aria-hidden size={26} className="shrink-0 text-primary-fg" />
        <div className="min-w-0 flex-[1_1_16rem]">
          <h2 className="text-lg font-semibold">{title}</h2>
          <p className="text-fg-muted">
            It is WordPress {version}.{" "}
            {chosen.length === 0
              ? held.length > 0
                ? "What stayed out is not chosen. Choose it to try it again, or to update without trying."
                : "Choose what to update."
              : first
                ? `They are tried on a copy first, for some minutes. What makes no page worse comes to ${site.name}.`
                : "If the site does not work after them, the old state comes back by itself."}
          </p>
        </div>
        <Button
          busy={busy}
          disabled={chosen.length === 0}
          aria-label={`${update} of ${site.name}`}
          onClick={() => (first ?? onUpdate)(updateRequest(chosen))}
        >
          {update}
        </Button>
      </div>
      {choosing ? (
        <fieldset className="flex flex-col gap-2">
          <legend className="sr-only">Updates of {site.name}</legend>
          {updates.map((u) => (
            <Checkbox
              key={u.id}
              label={u.label}
              aside={u.versions}
              checked={!left.has(u.id)}
              onChange={(e) => {
                const next = new Set(left);
                if (e.target.checked) next.delete(u.id);
                else next.add(u.id);
                setLeft(next);
              }}
            />
          ))}
        </fieldset>
      ) : (
        <ul
          aria-label={`Updates of ${site.name}`}
          className="divide-y divide-line border-t border-line"
        >
          {updates.map((u) => (
            <li key={u.id} className="flex flex-wrap justify-between gap-x-4 py-2.5">
              <span className="font-medium [overflow-wrap:anywhere]">{u.label}</span>
              <span className="text-fg-muted">{u.versions}</span>
            </li>
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-2.5">
        {updates.length > 1 && !choosing && (
          <Button
            aria-label={`Only some of them: updates of ${site.name}`}
            onClick={() => setChoosing(true)}
          >
            Only some of them
          </Button>
        )}
        {first && chosen.length > 0 && (
          <WithoutTrying
            site={site}
            busy={busy}
            n={chosen.length}
            onUpdate={() => onUpdate(updateRequest(chosen))}
          />
        )}
        {check}
      </div>
    </>
  );
}

/** For whoever is in a hurry, has no room for a copy, or wants one that made something worse. */
function WithoutTrying({
  site,
  busy,
  n,
  onUpdate,
}: {
  site: Site;
  busy: boolean;
  n: number;
  onUpdate: () => void;
}) {
  return (
    <Dialog
      title={`Update ${site.name} without trying?`}
      description="Visitors meet it at once."
      trigger={
        <Button busy={busy} aria-label={`Update without trying: ${site.name}`}>
          Update without trying
        </Button>
      }
      footer={
        <>
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <DialogClose asChild>
            <Button variant="primary" onClick={onUpdate}>
              Update now
            </Button>
          </DialogClose>
        </>
      }
    >
      <p>
        {n === 1 ? "The update is" : `The ${n} updates are`} made on the site itself, which takes
        less than a minute. Only its home page is looked at. If that does not work afterwards, the
        old state comes back by itself.
      </p>
    </Dialog>
  );
}

function Undo({
  site,
  madeAt,
  busy,
  onUndo,
}: {
  site: Site;
  madeAt: string;
  busy: boolean;
  onUndo: () => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-3 border-t border-line pt-3">
      <Dialog
        title={`Put ${site.name} back as it was?`}
        description={`The site goes back to the copy of ${madeAt}, from before the last change.`}
        trigger={
          <Button busy={busy} aria-label={`Undo the last change to the WordPress of ${site.name}`}>
            Undo the last change
          </Button>
        }
        footer={
          <>
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
            <DialogClose asChild>
              <Button variant="danger" onClick={onUndo}>
                Put it back
              </Button>
            </DialogClose>
          </>
        }
      >
        <p>
          What was written to the site since then is lost, such as posts, comments and orders.
          Uploaded files stay. Visitors cannot see the site while it is put back.
        </p>
      </Dialog>
      <p className="text-xs text-fg-muted">
        The copy of {madeAt} is kept for 7 days, or until the next update.
      </p>
    </div>
  );
}
