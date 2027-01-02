// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  CustomerService,
  type GetMoveResponse,
  type Move,
  type MoveChange,
  type MoveChoices,
  MoveChoicesSchema,
  MovePart,
  MoveService,
  MoveState,
  OldServerService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Columns,
  Dialog,
  DialogClose,
  Field,
  Notice,
  OnLamp,
  PageHead,
  SelectField,
  Skeleton,
  Spinner,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { compares } from "../../lib/comparisons.ts";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { atWords, describeNews, goesOn, partName, reportText } from "../../lib/moves.ts";
import { saveText } from "../../lib/saveFile.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { isSwitching, switchGoesOn, wasLive } from "../../lib/switches.ts";
import { useAction } from "../domains/useAction.ts";
import { TimeZones } from "../panel/TimeZones.tsx";
import { PlanChoice, useHasPlans, usePlanChoice } from "../plans/PlanChoice.tsx";
import { ComparisonCard, WorseHere } from "./ComparisonCard.tsx";
import { Becomes, ItsWay } from "./ItsWay.tsx";
import { State } from "./MoveList.tsx";
import { Lines, Report, Undecided } from "./MoveReport.tsx";
import { SwitchCard } from "./SwitchCard.tsx";

/** An account of another server, and how it becomes a project here (ADR-0060). */
export function MovePage({ id }: { id: string }) {
  const { data, error } = useQuery(MoveService.method.getMove, { id }, { staleTime: Infinity });
  if (!data) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <Skeleton className="h-96" />
    );
  }
  // For an account of a running server, something was chosen when it was put into the queue.
  return <Chosen id={id} before={data.move?.oldServerId ? data.choices : undefined} />;
}

function Chosen({ id, before }: { id: string; before: MoveChoices | undefined }) {
  const [name, setName] = useState<string>();
  const [customerId, setCustomerId] = useState(before?.customerId ?? "");
  const [timeZone, setTimeZone] = useState(
    () => before?.timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  );
  const [leaveOut, setLeaveOut] = useState<string[]>(before?.leaveOut ?? []);
  const choice = usePlanChoice(before?.planId);
  const wanted = useDebounced(name?.trim() ?? "", 400);
  const zone = useDebounced(timeZone.trim(), 400);
  const choices = create(MoveChoicesSchema, {
    projectName: wanted,
    customerId,
    planId: choice.plan?.id ?? "",
    timeZone: zone,
    leaveOut,
  });
  const {
    data: got,
    error,
    refetch,
    isPlaceholderData,
  } = useQuery(
    MoveService.method.getMove,
    { id, choices },
    {
      placeholderData: keepPreviousData,
      refetchInterval: (query) => {
        const m = query.state.data?.move;
        if (goesOn(m) || switchGoesOn(m?.switch)) return 2_000;
        // What waits for its time begins without anybody here.
        return compares(m?.comparison) ? 3_000 : m?.switch?.notBefore ? 15_000 : false;
      },
    },
  );
  // With a name or a time zone that is none, there is no new list: the last one stays.
  const [last, setLast] = useState<GetMoveResponse>();
  if (got && got !== last) setLast(got);
  const data = got ?? last;
  const m = data?.move;
  // What was typed last is on its way.
  const from = m?.oldServerId ? "on the old server" : "in the archive";
  const settling = isPlaceholderData || wanted !== (name?.trim() ?? "") || zone !== timeZone.trim();
  if (!m) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <Skeleton className="h-96" />
    );
  }
  // While it is switched over, that card says all there is. Once it is here, what can be done is beside.
  const now = m.brought ? (
    <Brought id={id} move={m} onChange={refetch} />
  ) : (
    !isSwitching(m.switch) && <Now id={id} data={data} onChange={refetch} />
  );
  const settled =
    !m.brought && !m.again && (m.state === MoveState.MOVED || m.state === MoveState.LIVE);
  const list = (
    <>
      {!settled && now}
      <WorseHere id={id} data={data} onChange={refetch} />
      {m.oldServerId && m.projectId && !m.projectRemoved && (
        <SwitchCard move={m} onChange={refetch} />
      )}
      {m.state === MoveState.LOOKED && !m.brought && (
        <Undecided lines={data.lines} leaveOut={leaveOut} onLeaveOut={setLeaveOut} />
      )}
      {m.state === MoveState.LOOKED && !m.brought && (
        <Card
          title="What becomes of it"
          description="The list below follows what you choose here. Nothing is made yet."
        >
          <div className="grid items-start gap-4 sm:grid-cols-2">
            <Field
              label="Name of the project"
              hint="The Linux user name: 3 to 16 lowercase letters and digits, starting with a letter. It cannot be changed later."
              value={name ?? data.choices?.projectName ?? ""}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={16}
            />
            <CustomerChoice value={customerId} onChange={setCustomerId} />
            <PlanChoice {...choice} without="It has the usual limits of this installation." />
            {data.lines.some((l) => l.part === MovePart.JOBS) && (
              <>
                <Field
                  label="Time zone of its jobs"
                  hint="That of the old server. The archive does not always say it."
                  value={timeZone}
                  onChange={(e) => setTimeZone(e.target.value)}
                  list="ik-time-zones"
                  autoComplete="off"
                  spellCheck={false}
                />
                <TimeZones />
              </>
            )}
          </div>
          <Start
            id={id}
            move={m}
            choices={choices}
            ready={!data.undecided && !settling && !error}
            undecided={data.undecided}
            onChange={refetch}
          />
        </Card>
      )}
      {(!m.brought || m.comparison) && <ComparisonCard id={id} data={data} onChange={refetch} />}
      {data.changes.length > 0 && <Changes changes={data.changes} />}
      {data.againReport && (
        <Report report={data.againReport} title="What came the last time" from={from} again />
      )}
      {data.report && (
        <Report
          report={data.report}
          title={data.againReport ? "What came the first time" : "What came of it"}
          broke={m.state === MoveState.FAILED}
          from={from}
          onSave={() => saveText(`${m.projectName || "move"}-report.txt`, reportText(data))}
        />
      )}
      {data.lines.length > 0 && (
        <Lines
          lines={data.lines}
          leaveOut={leaveOut}
          onLeaveOut={m.state === MoveState.LOOKED && !m.brought ? setLeaveOut : undefined}
          folded={settled}
        />
      )}
    </>
  );
  return (
    <>
      <Head move={m} />
      <ItsWay data={data} />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {m.projectId && !m.brought && m.state !== MoveState.GIVEN_UP ? (
        <Columns
          beside={
            <>
              {settled && now}
              <Becomes data={data} />
            </>
          }
        >
          {list}
        </Columns>
      ) : (
        list
      )}
    </>
  );
}

function Head({ move: m }: { move: Move }) {
  return (
    <PageHead
      title={m.accountName || m.archive}
      back={
        m.oldServerId ? (
          <Link to="/console/moves/from/$serverId" params={{ serverId: m.oldServerId }}>
            {m.oldServerHost}
          </Link>
        ) : (
          <Link to="/console/moves">Moves</Link>
        )
      }
      status={<State move={m} />}
    >
      {[
        m.domain,
        m.accountName && m.archive !== m.accountName ? m.archive : "",
        m.startedAt ? `begun ${formatTime(m.startedAt)}` : `looked into ${formatTime(m.createdAt)}`,
      ]
        .filter(Boolean)
        .join(" · ")}
    </PageHead>
  );
}

function CustomerChoice({ value, onChange }: { value: string; onChange: (id: string) => void }) {
  const me = useCurrentUser().data;
  const enabled = useHasPlans() && can(me, Permission.CustomersRead);
  const { data } = useQuery(CustomerService.method.listCustomers, {}, { enabled });
  if (!enabled) return null;
  return (
    <SelectField
      label="Customer"
      hint="Whose project it is. You can give it to another customer later."
      value={value}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">Nobody: it is a project of our own</option>
      {data?.customers.map((c) => (
        <option key={c.id} value={c.id}>
          {c.name}
        </option>
      ))}
    </SelectField>
  );
}

function Start({
  id,
  move,
  choices,
  ready,
  undecided,
  onChange,
}: {
  id: string;
  move: Move;
  choices: MoveChoices;
  ready: boolean;
  undecided: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MoveService, useTransport());
  const { busy, error, run } = useAction(onChange);
  return (
    <div className="mt-4 flex flex-col items-start gap-3">
      {undecided && (
        <Notice tone="warning">Something has to be decided first, as it says above.</Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="primary"
          disabled={!ready}
          busy={busy === "start"}
          onClick={() => run("start", () => client.startMove({ id, choices }))}
        >
          Move {move.accountName} here
        </Button>
        <Forget id={id} />
      </div>
      <p className="text-fg-muted">
        Its sites stay closed to visitors, and its jobs stopped, until you say that it goes live.
        Nothing changes on the old server.
      </p>
    </div>
  );
}

function Forget({ id }: { id: string }) {
  const client = createClient(MoveService, useTransport());
  const navigate = useNavigate();
  const { busy, error, run } = useAction(async () => {});
  return (
    <>
      <Button
        busy={busy === "forget"}
        onClick={() =>
          run(
            "forget",
            () => client.giveUp({ id }),
            () => navigate({ to: "/console/moves" }),
          )
        }
      >
        Not now
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}

/** What a customer brings by themselves: the staff see it, and can only end it (ADR-0066). */
function Brought({
  id,
  move: m,
  onChange,
}: {
  id: string;
  move: Move;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MoveService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const begun = m.startedAt !== undefined;
  const over = m.state === MoveState.LIVE || m.state === MoveState.GIVEN_UP;
  const says = (): string => {
    if (m.givingUp && m.state === MoveState.MOVING)
      return "It was given up. The project is being emptied.";
    switch (m.state) {
      case MoveState.LOOKING:
      case MoveState.MOVING:
        return atWords(m);
      case MoveState.LOOKED:
        return "The customer reads the list below, and has not begun yet.";
      case MoveState.MOVED:
        return "All of it is here. The customer looks at the sites, and goes live when they like.";
      case MoveState.LIVE:
        return `The customer went live ${formatTime(m.liveAt)}.`;
      case MoveState.GIVEN_UP:
        return "It was given up. The project is as it was before.";
      default:
        return m.problem;
    }
  };
  return (
    <Card title="Its customer brings it">
      <div className="flex flex-col items-start gap-3">
        <p className="break-words">
          {says()}{" "}
          {!m.projectRemoved && (
            <Link
              to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
              params={{ projectId: m.projectId, section: undefined }}
              className="font-medium underline underline-offset-4"
            >
              Open the project {m.projectName}
            </Link>
          )}
        </p>
        {!over && !m.givingUp && (
          <GiveUp
            name={m.projectName}
            brought
            begun={begun}
            from=""
            busy={busy === "giveUp"}
            onGiveUp={() => run("giveUp", () => client.giveUp({ id }))}
          />
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** What goes on, and what can be done now. */
function Now({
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
  const project = m.projectId && !m.projectRemoved && (
    <Link
      to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
      params={{ projectId: m.projectId, section: undefined }}
      className="font-medium underline underline-offset-4"
    >
      Open the project {m.projectName}
    </Link>
  );
  const servers = createClient(OldServerService, useTransport());
  const actions = (...what: ("live" | "again" | "changes" | "giveUp")[]) => (
    <div className="mt-3 flex flex-wrap items-center gap-2">
      {what.includes("again") && (
        <Button
          variant="primary"
          busy={busy === "again"}
          onClick={() => run("again", () => client.tryAgain({ id }))}
        >
          Try it again
        </Button>
      )}
      {what.includes("changes") &&
        (wasLive(m) ? (
          <Overwrite
            busy={busy === "changes"}
            onFetch={() =>
              run("changes", () =>
                servers.fetchChanges({
                  id: m.oldServerId,
                  users: [m.accountName],
                  overwrite: true,
                }),
              )
            }
          />
        ) : (
          <Button
            busy={busy === "changes"}
            onClick={() =>
              run("changes", () =>
                servers.fetchChanges({ id: m.oldServerId, users: [m.accountName] }),
              )
            }
          >
            Fetch what has changed
          </Button>
        ))}
      {what.includes("live") && (
        <Button
          variant={m.oldServerId ? "secondary" : "primary"}
          busy={busy === "live"}
          onClick={() => run("live", () => client.goLive({ id }))}
        >
          Go live
        </Button>
      )}
      {what.includes("giveUp") && (
        <GiveUp
          name={m.projectName}
          from={m.oldServerHost}
          busy={busy === "giveUp"}
          onGiveUp={() => run("giveUp", () => client.giveUp({ id }))}
        />
      )}
    </div>
  );
  const wrong = error && (
    <div className="mt-3">
      <Notice tone="danger">{error}</Notice>
    </div>
  );
  if (m.again) {
    return (
      <Card title="It gets what has changed">
        <div role="status" className="flex items-start gap-3">
          <Spinner />
          <p>{atWords(m)}</p>
        </div>
        <p className="mt-2 text-fg-muted">
          Its files and databases become what they are on {m.oldServerHost} by now, also where
          somebody changed them here. {project}
        </p>
        {m.state === MoveState.WAITING && actions("live", "giveUp")}
        {wrong}
      </Card>
    );
  }
  switch (m.state) {
    case MoveState.WAITING:
      return (
        <Card title="It is in the queue">
          <p>{atWords(m)}</p>
          <div className="mt-3">
            <Forget id={id} />
          </div>
          {wrong}
        </Card>
      );
    case MoveState.LOOKING:
    case MoveState.MOVING:
      return (
        <Card title={m.state === MoveState.LOOKING ? "It is being read" : "It is on its way here"}>
          <div role="status" className="flex items-start gap-3">
            <Spinner />
            <p>{atWords(m)}</p>
          </div>
          {m.state === MoveState.MOVING && (
            <p className="mt-2 text-fg-muted">
              You can close this page: it goes on. The project is held meanwhile, so nobody can
              change it.
            </p>
          )}
          {m.state === MoveState.MOVING && actions("giveUp")}
          {wrong}
        </Card>
      );
    case MoveState.UNUSABLE:
      return (
        <OnLamp
          title={m.oldServerId ? "This account cannot be taken" : "This archive cannot be taken"}
        >
          <p className="break-words">{m.problem}</p>
          <div>
            <Forget id={id} />
          </div>
        </OnLamp>
      );
    case MoveState.FAILED:
      return (
        <OnLamp title="It broke off">
          <p className="font-medium break-words">{m.problem}</p>
          <p>
            The project {m.projectName} is there, and still held.{" "}
            {m.oldServerId
              ? "If you try it again, it goes back into the queue, and files that are here already do not come again."
              : "If you try it again, the server empties it and begins anew."}
          </p>
          {m.projectRemoved ? actions("giveUp") : actions("again", "giveUp")}
          {wrong}
        </OnLamp>
      );
    case MoveState.MOVED:
      return (
        <Card title="It is here, and not live yet">
          <p>
            Look at its sites before visitors come: each has a link for that on its card. {project}
          </p>
          {m.oldServerId ? (
            <>
              <p className="mt-2">
                Then switch it over, below: visitors, mail and the DNS come along. Until then, you
                can fetch what has changed on {m.oldServerHost}, as often as you like. This is how
                it was there {formatTime(m.fetchedAt)}.
              </p>
              <p className="mt-2 text-fg-muted">
                If you would rather do that by hand, go live: its sites open and its jobs start
                here, and nothing changes on {m.oldServerHost}.
              </p>
            </>
          ) : (
            <p className="mt-2">
              Then go live. This opens its sites to visitors and starts its jobs. Visitors come here
              once the DNS of its domains leads here, and its jobs should not run on both servers.
            </p>
          )}
          {m.problem && (
            <div className="mt-3">
              <Notice tone="danger" title="The changes could not be fetched the last time">
                {m.problem}
              </Notice>
            </div>
          )}
          {m.oldServerId ? actions("changes", "live", "giveUp") : actions("live", "giveUp")}
          {wrong}
        </Card>
      );
    case MoveState.LIVE:
      return (
        <Notice tone="success" title="It is live">
          Its sites are open, and its jobs run since {formatTime(m.liveAt)}. {project}
        </Notice>
      );
    case MoveState.GIVEN_UP:
      return (
        <Notice tone="info" title="It was given up">
          The project was removed.{" "}
          {m.oldServerId
            ? "The account can be brought here again from the old server."
            : "The archive can be looked into again, for as long as it is on the server."}
        </Notice>
      );
    default:
      return null;
  }
}

/** Asks before what was written here, while the project was live, is overwritten. */
function Overwrite({ busy, onFetch }: { busy: boolean; onFetch: () => Promise<boolean> }) {
  const [asking, setAsking] = useState(false);
  return (
    <Dialog
      title="Overwrite what was written here?"
      description="The project was live here before somebody went back. What visitors wrote then is still in its files and databases. They become what they are on the old server."
      open={asking}
      onOpenChange={setAsking}
      trigger={<Button>Fetch what has changed</Button>}
      footer={
        <>
          <DialogClose asChild>
            <Button>Not now</Button>
          </DialogClose>
          <Button
            variant="danger"
            busy={busy}
            onClick={async () => {
              await onFetch();
              setAsking(false);
            }}
          >
            Overwrite it
          </Button>
        </>
      }
    />
  );
}

function GiveUp({
  name,
  from,
  brought = false,
  begun = true,
  busy,
  onGiveUp,
}: {
  name: string;
  /** Its customer brings it into a project that stays, and has begun to fill it. */
  brought?: boolean;
  begun?: boolean;
  /** The running server that it comes from; empty for an archive. */
  from: string;
  busy: boolean;
  onGiveUp: () => Promise<unknown>;
}) {
  const [asking, setAsking] = useState(false);
  return (
    <Dialog
      title="Give this move up?"
      description={
        brought
          ? `${begun ? `All that came into the project ${name} is deleted, and it is as it was before.` : `The project ${name} stays as it is.`} The backup that the customer uploaded is deleted.`
          : `The project ${name} is removed, with all that is in it here. ${from ? `The account stays on ${from}, which does not notice.` : "The archive stays, and the old server does not notice."}`
      }
      open={asking}
      onOpenChange={setAsking}
      trigger={<Button>Give it up</Button>}
      footer={
        <>
          <DialogClose asChild>
            <Button>Go on with it</Button>
          </DialogClose>
          <Button
            variant="danger"
            busy={busy}
            onClick={async () => {
              await onGiveUp();
              setAsking(false);
            }}
          >
            {brought ? (begun ? `Empty ${name}` : "Delete the backup") : `Remove ${name}`}
          </Button>
        </>
      }
    />
  );
}

/** How many changes are shown before somebody asks for the rest. */
const mostChanges = 20;

/** What was made, changed or removed on the old server since the account came (ADR-0063). */
function Changes({ changes }: { changes: MoveChange[] }) {
  const [all, setAll] = useState(false);
  return (
    <Card
      title="What has changed there since"
      description="What is new there was made here, too, unless somebody changed it here. What is gone there stays here."
    >
      <ul aria-label="What has changed there since" className="divide-y divide-line">
        {(all ? changes : changes.slice(0, mostChanges)).map((c, i) => (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: two changes can be about the same thing
            key={`${c.part}/${c.name}/${i}`}
            className="flex flex-col gap-1 py-2 sm:flex-row sm:items-start sm:gap-3"
          >
            <span className="shrink-0 sm:w-28">
              <Badge tone={describeNews(c.news).tone}>{describeNews(c.news).label}</Badge>
            </span>
            <span className="min-w-0 flex-1 break-words">
              <span className="font-medium">{c.name}</span>
              {c.text && <span className="text-fg-muted"> {c.text}</span>}
              <span className="block text-xs text-fg-muted">
                {partName(c.part)} · {formatTime(c.noticedAt)}
              </span>
            </span>
          </li>
        ))}
      </ul>
      {!all && changes.length > mostChanges && (
        <Button className="mt-3" onClick={() => setAll(true)}>
          Show all {changes.length}
        </Button>
      )}
    </Card>
  );
}
