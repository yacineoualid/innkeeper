// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Change,
  ChangeKind,
  type Release,
  type Updates as State,
  UpdateResult,
  UpdateService,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, Switch } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime, sentence } from "../../lib/format.ts";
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

/** Which version of Innkeeper runs, and what a newer one brings (ADR-0033). */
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
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const u = data?.updates;
  if (!u) return <Notice tone="danger">{errorMessage(error)}</Notice>;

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
  return (
    <div className="flex flex-col gap-4">
      {problem && <Notice tone="danger">{problem}</Notice>}
      {u.run && (goesOn(u.run) || u.run.result !== UpdateResult.INSTALLED || u.run.problem) && (
        <RunCard run={u.run} state={u} away={error !== null} />
      )}
      <Behind state={u} canManage={canManage} />
      <Card
        title={`Innkeeper ${u.version}`}
        description="The version that runs."
        actions={<Standing state={u} />}
      >
        <div className="flex flex-col gap-4 text-sm">
          {u.run?.endedAt &&
            u.run.result === UpdateResult.INSTALLED &&
            u.run.version === u.version && (
              <p>
                Installed on {formatTime(u.run.endedAt)}
                {u.run.startedBy && ` by ${u.run.startedBy}`}.
              </p>
            )}
          <p>{lookedText(u)}</p>
          {u.problem && (
            <Notice tone="warning" title="The last question had no answer">
              {sentence(u.problem)} Innkeeper asks again in an hour.
            </Notice>
          )}
          {canManage && (
            <>
              <Button
                className="w-fit"
                busy={busy === "look"}
                disabled={busy !== ""}
                onClick={() => void run("look", () => client.lookForUpdates({}))}
              >
                Look now
              </Button>
              <Switch
                label="Look for updates once a day"
                hint="Innkeeper asks GitHub which releases there are. GitHub learns this server's address, and nothing else about it. Turned off, nobody tells you of security fixes."
                checked={u.daily}
                disabled={busy !== ""}
                onChange={(v) => void run("daily", () => client.setDailyLook({ daily: v }))}
              />
            </>
          )}
        </div>
      </Card>
      {u.newer && <Newer release={u.newer} state={u} canManage={canManage} />}
    </div>
  );
}

function Standing({ state }: { state: State }) {
  if (state.newer) {
    return (
      <Badge tone={state.newer.mends.length > 0 ? "danger" : "info"}>
        {state.newer.version} available
      </Badge>
    );
  }
  return state.lookedAt ? <Badge tone="success">Newest version</Badge> : null;
}

function lookedText(u: State): string {
  if (!u.lookedAt) {
    return u.daily
      ? "Innkeeper has not looked for a newer version yet. It does so within ten minutes of its start, and then once a day."
      : "Innkeeper has not looked for a newer version.";
  }
  const when = `Innkeeper last looked for a newer version on ${formatTime(u.lookedAt)}`;
  return u.newer ? `${when}.` : `${when}, and there was none.`;
}

const groups: [ChangeKind, string][] = [
  [ChangeKind.BREAKING, "Works differently"],
  [ChangeKind.FEATURE, "New"],
  [ChangeKind.FIX, "Fixed"],
];

function Newer({
  release: r,
  state,
  canManage,
}: {
  release: Release;
  state: State;
  canManage: boolean;
}) {
  const version = r.tooFar ? r.from : r.version;
  const here = canManage && !state.impossible;
  return (
    <Card
      title={`Innkeeper ${r.version}`}
      description={r.date ? `Released on ${dayText(r.date)}.` : "A newer version."}
    >
      <div className="flex flex-col gap-5 text-sm">
        {r.mends.length > 0 && (
          <Notice
            tone="danger"
            title={
              r.mends.length === 1
                ? "It fixes a security problem that your version has"
                : `It fixes ${r.mends.length} security problems that your version has`
            }
          >
            <ul className="flex list-disc flex-col gap-1 pl-5">
              {[...new Set(r.mends)].map((m) => (
                <li key={m} className="break-words">
                  {m}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {r.tooFar && (
          <Notice tone="warning" title={`Install ${r.from} first`}>
            Your version is too old to go to {r.version} at once.
          </Notice>
        )}
        {canManage && state.impossible && <Notice tone="info">{state.impossible}</Notice>}
        {here ? (
          <>
            <InstallButton version={version} state={state} />
            <details>
              <summary className="w-fit cursor-pointer rounded-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
                By command line instead
              </summary>
              <div className="pt-3">
                <HowTo version={version} />
              </div>
            </details>
          </>
        ) : (
          <HowTo version={version} />
        )}
        {groups.map(([kind, title]) => (
          <Changes key={kind} title={title} changes={r.changes.filter((c) => c.kind === kind)} />
        ))}
        <a
          href={r.url}
          target="_blank"
          rel="noreferrer"
          className="w-fit font-medium underline underline-offset-4"
        >
          All about {r.version} on GitHub
        </a>
      </div>
    </Card>
  );
}

function HowTo({ version }: { version: string }) {
  return (
    <div className="flex flex-col gap-3">
      <p>
        Run these two commands on the main server, and then on the other servers. It takes some ten
        seconds, and your sites run on.
      </p>
      <CopyField
        label="Command to load the installer"
        value={`curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/download/v${version}/install.sh`}
      />
      <CopyField label="Command to run it" value={`sudo bash install.sh --version v${version}`} />
    </div>
  );
}

function Changes({ title, changes }: { title: string; changes: Change[] }) {
  if (changes.length === 0) return null;
  const texts = [...new Set(changes.map((c) => c.text))];
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      <h3 className="font-medium">{title}</h3>
      <ul className="flex list-disc flex-col gap-1 pl-5 text-fg-muted">
        {texts.map((text) => (
          <li key={text} className="break-words">
            {text}
          </li>
        ))}
      </ul>
    </section>
  );
}

/** A day such as 2026-12-25, as people write it where they are. */
function dayText(day: string): string {
  const date = new Date(`${day}T12:00:00Z`);
  return Number.isNaN(date.getTime())
    ? day
    : date.toLocaleDateString(undefined, { dateStyle: "long", timeZone: "UTC" });
}

/** Says on the console's first page that there is a newer version. */
export function UpdateNotice() {
  const newer = useUpdates().data?.updates?.newer;
  if (!newer) return null;
  const secure = newer.mends.length > 0;
  return (
    <Notice tone={secure ? "danger" : "info"} title={`Innkeeper ${newer.version} is available`}>
      {secure ? "It fixes a security problem that your version has. " : ""}
      <Link to="/console/updates" className="font-medium underline underline-offset-4">
        See what it changes, and how to update
      </Link>
    </Notice>
  );
}
