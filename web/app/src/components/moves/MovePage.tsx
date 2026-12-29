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
  type MoveLine,
  MovePart,
  type MoveReport,
  MoveService,
  MoveState,
  MoveWord,
  OldServerService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogClose,
  Field,
  Notice,
  SelectField,
  Spinner,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Download } from "lucide-react";
import { useState } from "react";
import { compares } from "../../lib/comparisons.ts";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  atWords,
  byPart,
  cameAlong,
  databaseTrouble,
  describeNews,
  describeWord,
  goesOn,
  mailboxWords,
  nameFiles,
  partName,
  reportText,
} from "../../lib/moves.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { saveText } from "../../lib/saveFile.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { isSwitching, switchGoesOn, wasLive } from "../../lib/switches.ts";
import { useAction } from "../domains/useAction.ts";
import { TimeZones } from "../panel/TimeZones.tsx";
import { PlanChoice, useHasPlans, usePlanChoice } from "../plans/PlanChoice.tsx";
import { ComparisonCard } from "./ComparisonCard.tsx";
import { State } from "./MoveList.tsx";
import { SwitchCard } from "./SwitchCard.tsx";

/** An account of another server, and how it becomes a project here (ADR-0060). */
export function MovePage({ id }: { id: string }) {
  const { data, error } = useQuery(MoveService.method.getMove, { id }, { staleTime: Infinity });
  if (!data) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <p className="text-fg-muted">Loading…</p>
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
  const settling = isPlaceholderData || wanted !== (name?.trim() ?? "") || zone !== timeZone.trim();
  if (!m) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <p className="text-fg-muted">Loading…</p>
    );
  }
  return (
    <>
      <Head move={m} />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {/* While it is switched over, that card says all there is. */}
      {!isSwitching(m.switch) && <Now id={id} data={data} onChange={refetch} />}
      {m.oldServerId && m.projectId && !m.projectRemoved && (
        <SwitchCard move={m} onChange={refetch} />
      )}
      {m.state === MoveState.LOOKED && (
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
      <ComparisonCard id={id} data={data} onChange={refetch} />
      {data.changes.length > 0 && <Changes changes={data.changes} />}
      {data.againReport && (
        <Report data={data} report={data.againReport} title="What came the last time" again />
      )}
      {data.report && (
        <Report
          data={data}
          report={data.report}
          title={data.againReport ? "What came the first time" : "What came of it"}
        />
      )}
      {data.lines.length > 0 && (
        <Lines
          lines={data.lines}
          leaveOut={leaveOut}
          onLeaveOut={m.state === MoveState.LOOKED ? setLeaveOut : undefined}
        />
      )}
    </>
  );
}

function Head({ move: m }: { move: Move }) {
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold break-words">{m.accountName || m.archive}</h1>
        <State move={m} />
      </div>
      <p className="break-words text-fg-muted">
        {m.oldServerId && (
          <>
            From{" "}
            <Link
              to="/console/moves/from/$serverId"
              params={{ serverId: m.oldServerId }}
              className="underline underline-offset-4"
            >
              {m.oldServerHost}
            </Link>
            {" · "}
          </>
        )}
        {[
          m.domain,
          m.accountName && m.archive !== m.accountName ? m.archive : "",
          m.startedAt
            ? `begun ${formatTime(m.startedAt)}`
            : `looked into ${formatTime(m.createdAt)}`,
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
    </div>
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
        <Notice tone="warning">
          Something is still to be decided: look for the word Decide in the list.
        </Notice>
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
      to="/panel/projects/$projectId/{-$section}"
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
        <div className="flex flex-col items-start gap-3">
          <Notice
            tone="danger"
            title={m.oldServerId ? "This account cannot be taken" : "This archive cannot be taken"}
          >
            {m.problem}
          </Notice>
          <Forget id={id} />
        </div>
      );
    case MoveState.FAILED:
      return (
        <Card title="It broke off">
          <Notice tone="danger">{m.problem}</Notice>
          <p className="mt-3">
            The project {m.projectName} is there, and still held.{" "}
            {m.oldServerId
              ? "If you try it again, it goes back into the queue, and files that are here already do not come again."
              : "If you try it again, the server empties it and begins anew."}
          </p>
          {m.projectRemoved ? actions("giveUp") : actions("again", "giveUp")}
          {wrong}
        </Card>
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
  busy,
  onGiveUp,
}: {
  name: string;
  /** The running server that it comes from; empty for an archive. */
  from: string;
  busy: boolean;
  onGiveUp: () => Promise<unknown>;
}) {
  const [asking, setAsking] = useState(false);
  return (
    <Dialog
      title="Give this move up?"
      description={`The project ${name} is removed, with all that is in it here. ${from ? `The account stays on ${from}, which does not notice.` : "The archive stays, and the old server does not notice."}`}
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
            Remove {name}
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

/** What came of it, with what somebody has to look at first. */
function Report({
  data,
  report: r,
  title,
  again = false,
}: {
  data: GetMoveResponse;
  report: MoveReport;
  title: string;
  /** It says what has changed. */
  again?: boolean;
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
        !again && (
          <Button
            size="sm"
            onClick={() =>
              saveText(`${data.move?.projectName || "move"}-report.txt`, reportText(data))
            }
          >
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
        {!again && data.move?.state !== MoveState.FAILED && <p>{cameAlong(r)}</p>}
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
            {data.move?.oldServerId ? "on the old server" : "in the archive"}:{" "}
            {messages.toLocaleString("en-GB")} {messages === 1n ? "message" : "messages"}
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
function Lines({
  lines,
  leaveOut,
  onLeaveOut,
}: {
  lines: MoveLine[];
  leaveOut: string[];
  onLeaveOut: ((names: string[]) => void) | undefined;
}) {
  const totals = [MoveWord.DECIDE, MoveWord.CHANGES, MoveWord.STAYS, MoveWord.COMES]
    .map((word) => ({ ...describeWord(word), n: lines.filter((l) => l.word === word).length }))
    .filter((t) => t.n > 0);
  return (
    <Card
      title="The list"
      description={
        <span className="flex flex-wrap gap-2">
          {totals.map((t) => (
            <Badge key={t.label} tone={t.tone}>
              {t.label}: {t.n}
            </Badge>
          ))}
        </span>
      }
    >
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
                  </span>
                  <span className="min-w-0 flex-1 break-words">
                    <span className="font-medium">{l.name}</span>
                    {l.text && <span className="text-fg-muted"> {l.text}</span>}
                  </span>
                  {onLeaveOut && l.part === MovePart.SITES && (
                    <LeaveOut line={l} leaveOut={leaveOut} onChange={onLeaveOut} />
                  )}
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </Card>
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
