// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Change,
  ChangeKind,
  type Release,
  type Updates as State,
  SystemService,
  UpdateResult,
  UpdateService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Columns,
  Dialog,
  Facts,
  Notice,
  OnLamp,
  PageHead,
  Rule,
  Rules,
  Skeleton,
  Switch,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { goesOn } from "../../lib/updates.ts";
import { useOutdated } from "../../lib/version.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { Behind, InstallButton, RunCard } from "./Install.tsx";

function useUpdates() {
  return useQuery(
    UpdateService.method.getUpdates,
    {},
    {
      // An update takes seconds, and the panel is away on the way.
      refetchInterval: (query) => (goesOn(query.state.data?.updates?.run) ? 1_500 : 300_000),
      retry: false,
    },
  );
}

/** Which version of Innkeeper runs, and what a newer one brings (ADR-0033, ADR-0085). */
export function Updates({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const { data, error, isPending, refetch } = useUpdates();
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<string>();
  // Nothing is lost here by loading the new version's page. But not while the
  // update goes on: the installer starts the edge again after the control plane,
  // and a page that is loaded at that moment stays empty.
  const outdated = useOutdated();
  const going = goesOn(data?.updates?.run);
  const away = error !== null;
  useEffect(() => {
    if (!outdated || going || away) return;
    let gone = false;
    // What is here may be from before the update began.
    void refetch().then(({ data }) => {
      if (!gone && data && !goesOn(data.updates?.run)) window.location.reload();
    });
    return () => {
      gone = true;
    };
  }, [outdated, going, away, refetch]);
  const u = data?.updates;
  if (!u) {
    return (
      <div className="flex flex-col gap-5">
        <PageHead title="Updates" />
        {isPending ? (
          <Skeleton className="h-64" />
        ) : (
          <Notice tone="danger">{errorMessage(error)}</Notice>
        )}
      </div>
    );
  }

  const client = createClient(UpdateService, transport);
  async function run(what: string, call: () => Promise<unknown>) {
    setBusy(what);
    setProblem(undefined);
    try {
      await call();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy("");
      await queryClient.invalidateQueries();
    }
  }
  const mends = (u.newer?.mends.length ?? 0) > 0;
  // By itself, what ended well is no news.
  const tells = u.run && (going || u.run.result !== UpdateResult.INSTALLED || u.run.problem);
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Updates"
        status={!u.newer && u.lookedAt && <Badge tone="success">Newest version</Badge>}
      >
        {howItIs(u)}
      </PageHead>
      {problem && <Notice tone="danger">{problem}</Notice>}
      {u.newer && mends && !going && <Mends release={u.newer} state={u} canManage={canManage} />}
      {u.run && tells && <RunCard run={u.run} state={u} away={away} />}
      <Behind state={u} canManage={canManage} />
      <Columns
        beside={
          <>
            <Rules label="How it works">
              <Rule
                name="Looking for updates"
                holds={u.daily ? "Once a day, at GitHub" : "Only when somebody asks"}
                action={
                  <Switch
                    label="Look for updates once a day"
                    hideLabel
                    checked={u.daily}
                    disabled={!canManage || busy !== ""}
                    onChange={(v) => void run("daily", () => client.setDailyLook({ daily: v }))}
                  />
                }
                below={
                  <div className="flex flex-col items-start gap-3">
                    {u.problem && (
                      <Notice tone="warning" title="The last question had no answer">
                        {sentence(u.problem)} Innkeeper asks again in an hour.
                      </Notice>
                    )}
                    {canManage && (
                      <Button
                        size="sm"
                        busy={busy === "look"}
                        disabled={busy !== ""}
                        onClick={() => void run("look", () => client.lookForUpdates({}))}
                      >
                        Look now
                      </Button>
                    )}
                  </div>
                }
              >
                {lookedText(u)}{" "}
                {u.daily
                  ? "GitHub learns this server's address, and nothing else about it."
                  : "Nobody tells you of holes that were closed."}
              </Rule>
              <Rule name="Installing them" holds="You do it">
                Nothing changes here without you.
              </Rule>
            </Rules>
            <WhatRuns state={u} />
          </>
        }
      >
        {u.newer && !mends && !going && (
          <Card
            title={`${u.newer.version} is there`}
            description={u.newer.date ? `Since ${dayText(u.newer.date)}.` : "A newer version."}
          >
            <div className="flex flex-col items-start gap-4">
              <First release={u.newer} state={u} canManage={canManage} />
            </div>
          </Card>
        )}
        <Card
          title={u.servers.length > 1 ? "One after the other" : "Where it runs"}
          description={
            u.servers.length > 1
              ? "An update begins with the main server, and goes on by itself from one to the next."
              : undefined
          }
        >
          <ol aria-label="Servers and their versions" className="divide-y divide-line">
            {u.servers.map((s) => (
              <li key={s.nodeId} className="flex items-center justify-between gap-4 py-2.5">
                <span>
                  <span className="font-medium">{s.name}</span>{" "}
                  {s.main && (
                    <span className="block text-fg-muted">
                      The main one. The panel is away for a moment
                    </span>
                  )}
                </span>{" "}
                <span className="tabular-nums">
                  {s.version || "Not known"}
                  {s.behind && <span className="block text-fg-muted">Older</span>}
                </span>
              </li>
            ))}
          </ol>
        </Card>
        {u.newer && <WhatIsInIt release={u.newer} />}
      </Columns>
    </div>
  );
}

function howItIs(u: State): string {
  const runs = `${u.version} runs here.`;
  if (u.newer) return `${runs} ${u.newer.version} is there.`;
  return u.lookedAt ? `${runs} There is nothing newer.` : runs;
}

function lookedText(u: State): string {
  if (!u.lookedAt) {
    return u.daily
      ? "It has not looked yet, and does so within ten minutes of its start."
      : "It has never looked.";
  }
  return `It last looked on ${formatTime(u.lookedAt)}.`;
}

/** A version that closes a hole in the one that runs: that is on the lamp. */
function Mends({
  release: r,
  state,
  canManage,
}: {
  release: Release;
  state: State;
  canManage: boolean;
}) {
  const mends = [...new Set(r.mends)];
  return (
    <OnLamp
      title={
        mends.length === 1
          ? `${r.version} closes a hole that your version has`
          : `${r.version} closes ${mends.length} holes that your version has`
      }
    >
      <div className="flex flex-col items-start gap-4 text-sm">
        {mends.length === 1 ? (
          <p>{sentence(mends[0] ?? "")}</p>
        ) : (
          <ul className="flex list-disc flex-col gap-1 ps-5">
            {mends.map((m) => (
              <li key={m} className="break-words">
                {m}
              </li>
            ))}
          </ul>
        )}
        <First release={r} state={state} canManage={canManage} lit />
      </div>
    </OnLamp>
  );
}

/** The way to a newer version: a button here, or commands. */
function First({
  release: r,
  state,
  canManage,
  lit = false,
}: {
  release: Release;
  state: State;
  canManage: boolean;
  lit?: boolean;
}) {
  const [shows, setShows] = useState(false);
  const version = r.tooFar ? r.from : r.version;
  const here = canManage && !state.impossible;
  const way = (
    <button
      type="button"
      onClick={() => setShows(true)}
      className={
        lit
          ? "rounded-sm font-medium underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp"
          : textLink
      }
    >
      {here ? "By command line instead" : "Show the commands for it"}
    </button>
  );
  return (
    <>
      {r.tooFar && (
        <p>
          <strong className="font-semibold">Install {r.from} first.</strong> Your version is too old
          to go to {r.version} at once.
        </p>
      )}
      {canManage && state.impossible && <p>{sentence(state.impossible)}</p>}
      <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
        {here && <InstallButton version={version} state={state} lit={lit} />}
        {way}
      </div>
      {here && <p>It takes some ten seconds on each server, and your sites run on.</p>}
      <Dialog
        open={shows}
        onOpenChange={setShows}
        title={`Install ${version} by command line`}
        description="Run these two commands on the main server, and then on the other servers. It takes some ten seconds, and your sites run on."
        footer={<Button onClick={() => setShows(false)}>Close</Button>}
      >
        <div className="flex flex-col gap-3">
          <CopyField
            label="Command to load the installer"
            value={`curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/download/v${version}/install.sh`}
          />
          <CopyField
            label="Command to run it"
            value={`sudo bash install.sh --version v${version}`}
          />
        </div>
      </Dialog>
    </>
  );
}

const groups: [ChangeKind, string][] = [
  [ChangeKind.BREAKING, "Works differently"],
  [ChangeKind.FIX, "Mended"],
  [ChangeKind.FEATURE, "New"],
];

function WhatIsInIt({ release: r }: { release: Release }) {
  return (
    <Card title={`What is in ${r.version}`}>
      <div className="flex flex-col gap-4">
        {groups.map(([kind, title]) => (
          <Changes key={kind} title={title} changes={r.changes.filter((c) => c.kind === kind)} />
        ))}
        <a href={r.url} target="_blank" rel="noreferrer" className={`w-fit ${textLink}`}>
          All about {r.version} on GitHub
        </a>
      </div>
    </Card>
  );
}

function Changes({ title, changes }: { title: string; changes: Change[] }) {
  if (changes.length === 0) return null;
  const texts = [...new Set(changes.map((c) => c.text))];
  return (
    <section aria-label={title} className="flex flex-col gap-1.5">
      <h3 className="font-semibold">{title}</h3>
      <ul className="flex list-disc flex-col gap-1 ps-5">
        {texts.map((text) => (
          <li key={text} className="break-words">
            {text}
          </li>
        ))}
      </ul>
    </section>
  );
}

/** What runs here, to the letter. */
function WhatRuns({ state: u }: { state: State }) {
  const { data, error } = useQuery(SystemService.method.getVersion);
  const by = u.run?.startedBy ? `, by ${u.run.startedBy}` : "";
  const facts: [string, string][] = [["Innkeeper", u.version]];
  if (u.run?.endedAt && u.run.result === UpdateResult.INSTALLED && u.run.version === u.version) {
    facts.push(["Installed", `${formatTime(u.run.endedAt)}${by}`]);
  }
  if (data) {
    if (data.buildTime) facts.push(["Built", formatDate(data.buildTime)]);
    if (data.commit) facts.push(["Built from", data.commit.slice(0, 12)]);
    facts.push(["With", data.goVersion], ["For", data.platform]);
  }
  return (
    <Card title="What runs now">
      <Facts facts={facts} />
      {error && (
        <p className="text-danger-fg">
          The control plane did not answer: {error.message}. Check that innkeeper-core is running.
        </p>
      )}
    </Card>
  );
}

/** A day such as 2026-12-25, as people write it where they are. */
function dayText(day: string): string {
  const date = new Date(`${day}T12:00:00Z`);
  return Number.isNaN(date.getTime())
    ? day
    : date.toLocaleDateString(undefined, { dateStyle: "long", timeZone: "UTC" });
}
