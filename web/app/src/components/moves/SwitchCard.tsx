// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type GetSwitchResponse,
  type Move,
  type Switch,
  type SwitchDomain,
  SwitchJob,
  type SwitchObstacle,
  SwitchObstacleKind,
  type SwitchRecord,
  SwitchService,
  SwitchState,
  SwitchStep,
} from "@innkeeper/api";
import { Badge, Button, Card, Dialog, DialogClose, Notice, Spinner } from "@innkeeper/ui";
import { Check, Circle, RefreshCw } from "lucide-react";
import { useState } from "react";
import { worseHere } from "../../lib/comparisons.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  canCancel,
  canSwitch,
  describeSwitch,
  isDone,
  isNoticed,
  isSwitching,
  pauseWords,
  placeOf,
  stepsOf,
  switchGoesOn,
} from "../../lib/switches.ts";
import { useAction } from "../domains/useAction.ts";
import { SwitchDialog } from "./SwitchDialog.tsx";
import { SwitchLetter } from "./SwitchLetter.tsx";

/** The word for a switch beside others; nothing if nobody wanted one yet. */
export function SwitchBadge({ move: m }: { move: Move }) {
  const d = describeSwitch(m.switch);
  return d ? <Badge tone={d.tone}>{d.label}</Badge> : null;
}

/** How visitors, mail and records come here from the old server, and go back (ADR-0064). */
export function SwitchCard({
  move: m,
  onChange,
}: {
  move: Move;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(SwitchService, useTransport());
  const { data, error, refetch } = useQuery(
    SwitchService.method.getSwitch,
    { id: m.id },
    { refetchInterval: (q) => (switchGoesOn(q.state.data?.switch) ? 2_000 : 30_000) },
  );
  const {
    busy,
    error: wrong,
    run,
  } = useAction(async () => {
    await Promise.all([refetch(), onChange()]);
  });
  const s = data?.switch;
  if (!data) {
    return error ? <Notice tone="danger">{errorMessage(error)}</Notice> : null;
  }
  if (!s?.here && !canSwitch(m) && !isSwitching(s) && !canCancel(s)) return null;
  const ids = [m.id];
  return (
    <Card
      title="The switch"
      description={
        s?.here
          ? undefined
          : `Visitors, mail and the DNS of its domains come here from ${m.oldServerHost}, and nothing that somebody writes meanwhile is lost.`
      }
    >
      <div className="flex flex-col gap-4">
        {s && isSwitching(s) && <Progress s={s} />}
        {s?.state === SwitchState.WAITING && s.job === SwitchJob.SWITCH && (
          <p>
            {s.notBefore
              ? `It is switched over on ${formatTime(s.notBefore)}.`
              : "It waits for its turn: another account is being switched over."}
          </p>
        )}
        {canCancel(s) && (
          <div className="flex flex-col items-start gap-2">
            <Button
              busy={busy === "cancel"}
              onClick={() => run("cancel", () => client.cancelSwitches({ ids }))}
            >
              {s?.state === SwitchState.RUNNING ? "Stop, and have the old site go on" : "Cancel it"}
            </Button>
          </div>
        )}
        {s?.state === SwitchState.FAILED && s.problem && (
          <Notice
            tone="danger"
            title={s.here ? "Not all of it worked" : "It did not work the last time"}
          >
            {s.problem}
            {!s.here && s.job === SwitchJob.SWITCH && " The old site goes on as it was."}
          </Notice>
        )}
        {s && s.notes.length > 0 && !isSwitching(s) && (
          <Notice tone="warning" title="This could not be done">
            <ul className="list-disc ps-5">
              {s.notes.map((n) => (
                <li key={n} className="break-words">
                  {n}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {s?.here && !isSwitching(s) ? (
          <Here
            move={m}
            data={data}
            s={s}
            busy={busy}
            onLead={() => run("lead", () => client.leadAgain({ id: m.id }))}
            onBack={() => run("back", () => client.goBack({ id: m.id }))}
            onLook={() => run("look", () => client.lookAgain({ ids }))}
            onChange={async () => {
              await refetch();
            }}
          />
        ) : (
          canSwitch(m) && (
            <Before
              move={m}
              data={data}
              busy={busy}
              wrong={wrong}
              onRead={() => run("read", () => client.readRecords({ ids }))}
              onReady={() => run("ready", () => client.getReady({ ids }))}
              onSwitch={async (what) => {
                let why = "";
                const ok = await run("switch", async () => {
                  const res = await client.switchOver({ ids, ...what });
                  why = res.held[0]?.why ?? "";
                  if (why) throw new Error(why);
                });
                return ok;
              }}
            />
          )
        )}
        {wrong && <Notice tone="danger">{wrong}</Notice>}
      </div>
    </Card>
  );
}

function Progress({ s }: { s: Switch }) {
  const { all, at } = stepsOf(s);
  const freeing = s.step === SwitchStep.FREE && s.job === SwitchJob.SWITCH;
  if (freeing) {
    return (
      <div role="status" className="flex items-start gap-3">
        <Spinner />
        <p>It did not work, and the old sites go on. {s.problem}</p>
      </div>
    );
  }
  return (
    <div>
      <ol aria-label="Steps" className="flex flex-col gap-2">
        {all.map((x, i) => (
          <li
            key={x.step}
            aria-current={i === at ? "step" : undefined}
            className={i > at ? "flex items-start gap-3 text-fg-muted" : "flex items-start gap-3"}
          >
            <span className="mt-0.5 flex size-5 shrink-0 items-center justify-center">
              {i < at ? (
                <Check aria-label="Done" size={16} className="text-success-fg" />
              ) : i === at ? (
                <Spinner />
              ) : (
                <Circle aria-label="Still to come" size={10} />
              )}
            </span>
            <span className={i === at ? "font-medium" : undefined}>{x.text}</span>
          </li>
        ))}
      </ol>
      <p className="mt-3 text-fg-muted">You can close this page: it goes on.</p>
    </div>
  );
}

function Before({
  move: m,
  data,
  busy,
  wrong,
  onRead,
  onReady,
  onSwitch,
}: {
  move: Move;
  data: GetSwitchResponse;
  busy: string;
  wrong: string | undefined;
  onRead: () => Promise<unknown>;
  onReady: () => Promise<unknown>;
  onSwitch: Parameters<typeof SwitchDialog>[0]["onSwitch"];
}) {
  const s = data.switch;
  const reads =
    s !== undefined &&
    (s.job === SwitchJob.READ || s.job === SwitchJob.READY) &&
    (s.state === SwitchState.RUNNING || s.state === SwitchState.WAITING);
  // What somebody wrote here is asked about in the dialog.
  const stopped = (o: SwitchObstacle) => o.stops && o.kind !== SwitchObstacleKind.WAS_LIVE;
  const stops = data.obstacles.filter(stopped);
  const others = data.obstacles.filter((o) => !stopped(o));
  return (
    <>
      {stops.length > 0 && (
        <Notice tone="warning" title="Something is in the way">
          <List all={stops.map((o) => o.text)} />
        </Notice>
      )}
      {others.length > 0 && (
        <div>
          <p className="font-medium">Good to know before</p>
          <List all={others.map((o) => o.text)} muted />
        </div>
      )}
      {reads ? (
        <div role="status" className="flex items-start gap-3">
          <Spinner />
          <p>The DNS records on {m.oldServerHost} are being read.</p>
        </div>
      ) : s?.readAt ? (
        <Records records={data.records} elsewhere={data.elsewhere} s={s} host={m.oldServerHost} />
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <SwitchDialog
          moves={[m]}
          host={m.oldServerHost}
          disabled={stops.length > 0}
          busy={busy === "switch"}
          error={busy === "" ? wrong : undefined}
          quiet={worseHere(m)}
          onSwitch={onSwitch}
        />
        <Button busy={busy === "ready" || (reads && s?.job === SwitchJob.READY)} onClick={onReady}>
          {s?.readyAt ? "Get ready again" : "Get ready"}
        </Button>
        <Button busy={busy === "read" || (reads && s?.job === SwitchJob.READ)} onClick={onRead}>
          {s?.readAt ? "Read the records again" : "Show what changes in its DNS"}
        </Button>
      </div>
      <p className="text-fg-muted">
        <span className="font-medium text-fg">Get ready</span> a day before, if you can: others then
        remember these records for five minutes instead of hours. The switch works without it, too,
        as the old server leads everybody here.
      </p>
    </>
  );
}

function List({ all, muted }: { all: string[]; muted?: boolean }) {
  return (
    <ul className={muted ? "mt-1 list-disc ps-5 text-fg-muted" : "list-disc ps-5"}>
      {all.map((t) => (
        <li key={t} className="break-words">
          {t}
        </li>
      ))}
    </ul>
  );
}

function Records({
  records,
  elsewhere,
  s,
  host,
}: {
  records: SwitchRecord[];
  elsewhere: string[];
  s: Switch;
  host: string;
}) {
  return (
    <div className="flex flex-col gap-3">
      {s.readyAt && (
        <p>
          The records are ready since {formatTime(s.readyAt)}.{" "}
          {isNoticed(s)
            ? "Everybody has noticed by now."
            : `By ${formatTime(s.noticedAt)}, everybody has noticed.`}
        </p>
      )}
      {records.length > 0 ? (
        <div>
          <p className="font-medium">What changes in the DNS on {host}</p>
          <ul aria-label={`What changes in the DNS on ${host}`} className="divide-y divide-line">
            {records.map((r) => (
              <li
                key={`${r.name}/${r.type}/${r.before}`}
                className="grid gap-x-4 gap-y-0.5 py-2 wrap-anywhere sm:grid-cols-[2fr_3fr_3fr]"
              >
                <span>
                  <span className="text-fg-muted">{r.type}</span> {r.name}
                </span>
                <span>
                  <span className="text-fg-muted">Now:</span> {r.before || "not there"}
                </span>
                <span>
                  <span className="text-fg-muted">Then:</span> {r.after || "taken out"}
                </span>
              </li>
            ))}
          </ul>
        </div>
      ) : (
        <p className="text-fg-muted">No record on {host} has to change.</p>
      )}
      {elsewhere.length > 0 && (
        <p className="break-words">
          The DNS of {elsewhere.join(", ")} is elsewhere. After the switch, you can write to the
          customer what to change there. Nobody has to hurry with it.
        </p>
      )}
    </div>
  );
}

function Here({
  move: m,
  data,
  s,
  busy,
  onLead,
  onBack,
  onLook,
  onChange,
}: {
  move: Move;
  data: GetSwitchResponse;
  s: Switch;
  busy: string;
  onLead: () => Promise<unknown>;
  onBack: () => Promise<boolean>;
  onLook: () => Promise<unknown>;
  onChange: () => Promise<unknown>;
}) {
  const again = s.state === SwitchState.FAILED || s.notes.length > 0;
  const pause = pauseWords(s);
  const led = data.sites.filter((x) => x.ledAt);
  return (
    <>
      <p>
        It was switched over on {formatTime(s.switchedAt)}.
        {pause && ` For ${pause}, visitors read One moment.`}{" "}
        {s.led && `Since then, ${m.oldServerHost} leads here whoever still comes there.`}
      </p>
      {s.led && (
        <p className="text-fg-muted">
          {led.length === 0
            ? "Nobody came by way of it yet."
            : `Last visitors by way of it: ${led.map((x) => `${x.name} ${formatTime(x.ledAt)}`).join(", ")}.`}
        </p>
      )}
      <Domains
        domains={data.domains}
        lookedAt={formatTime(data.lookedAt, "")}
        busy={busy === "look"}
        onLook={onLook}
      />
      {data.letterNeeded && <SwitchLetter id={m.id} data={data} onChange={onChange} />}
      <div className="flex flex-wrap items-center gap-2">
        {again && (
          <Button variant={s.led ? "secondary" : "primary"} busy={busy === "lead"} onClick={onLead}>
            Try that again
          </Button>
        )}
        <GoBack move={m} busy={busy === "back"} onBack={onBack} />
      </div>
    </>
  );
}

function Domains({
  domains,
  lookedAt,
  busy,
  onLook,
}: {
  domains: SwitchDomain[];
  lookedAt: string;
  busy: boolean;
  onLook: () => Promise<unknown>;
}) {
  if (domains.length === 0) {
    return <p className="text-fg-muted">Innkeeper looks soon where its domains lead.</p>;
  }
  return (
    <div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="font-medium">Where its domains lead</p>
        <Button size="sm" busy={busy} onClick={onLook}>
          <RefreshCw aria-hidden size={14} />
          Look again
        </Button>
      </div>
      <ul aria-label="Where its domains lead" className="divide-y divide-line">
        {domains.map((d) => (
          <li key={d.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
            <span className="font-medium break-all">{d.name}</span>{" "}
            <Badge tone={isDone(d) ? "success" : "neutral"}>
              {isDone(d) ? "Needs the old server no more" : "Still needs the old server"}
            </Badge>{" "}
            <span className="text-sm text-fg-muted">
              {[
                `site: ${placeOf(d.web)}`,
                d.hasMail ? `mail: ${placeOf(d.mail)}` : "",
                `name servers: ${placeOf(d.servers)}`,
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          </li>
        ))}
      </ul>
      {lookedAt && <p className="text-xs text-fg-muted">As of {lookedAt}.</p>}
    </div>
  );
}

/** Asks before an account goes back, and says what was written here since. */
function GoBack({
  move: m,
  busy,
  onBack,
}: {
  move: Move;
  busy: boolean;
  onBack: () => Promise<boolean>;
}) {
  const [asking, setAsking] = useState(false);
  return (
    <Dialog
      title={`Go back to ${m.oldServerHost}?`}
      description={`${m.accountName} is served there again, as it was at the switch, with its jobs and its DNS records. The project here is closed to visitors.`}
      open={asking}
      onOpenChange={setAsking}
      trigger={<Button>Go back</Button>}
      footer={
        <>
          <DialogClose asChild>
            <Button>Stay here</Button>
          </DialogClose>
          <Button
            variant="danger"
            busy={busy}
            onClick={async () => {
              if (await onBack()) setAsking(false);
            }}
          >
            Go back
          </Button>
        </>
      }
    >
      {asking && <Written id={m.id} />}
    </Dialog>
  );
}

const count = (n: bigint, one: string, many: string) =>
  `${n.toLocaleString("en-GB")} ${n === 1n ? one : many}`;

function Written({ id }: { id: string }) {
  const { data, error } = useQuery(SwitchService.method.countWritten, { id }, { retry: false });
  if (!data) {
    return error ? (
      <Notice tone="warning" title="Nobody knows what was written here since the switch">
        {errorMessage(error)}
      </Notice>
    ) : (
      <div role="status" className="flex items-start gap-3">
        <Spinner />
        <p>Innkeeper counts what was written here since the switch.</p>
      </div>
    );
  }
  const what = [
    data.files > 0n &&
      `${count(data.files, "file", "files")}, such as ${data.examples.slice(0, 3).join(", ")}`,
    data.databases.length > 0 &&
      `the ${data.databases.length === 1 ? "database" : "databases"} ${data.databases.join(", ")}`,
    ...data.mailboxes.map((b) => `${count(b.messages, "message", "messages")} in ${b.address}`),
  ].filter((x): x is string => !!x);
  if (what.length === 0) {
    return <p>Nothing was written here since {formatTime(data.since)}.</p>;
  }
  return (
    <Notice
      tone="warning"
      title={`This was written here since ${formatTime(data.since)}, and stays here`}
    >
      <List all={what} />
      <p className="mt-2">
        The old server does not get it. An order that was taken here has to be entered there by
        hand.
      </p>
    </Notice>
  );
}
