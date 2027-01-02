// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  HelpService,
  HostingService,
  type MyTicket,
  type TicketName,
  TicketState,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Columns,
  Notice,
  PageHead,
  SegmentedControl,
  TextArea,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { type FormEvent, useState } from "react";
import { ownDoings, projectDoings } from "../../../lib/doings.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { namedIn } from "../../../lib/fromAnswer.ts";
import { atWhen } from "../../../lib/glance.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import { customersWith, Permission, useCurrentUser } from "../../../lib/session.ts";
import { Feature, useInstallation } from "../../../lib/setup.ts";
import { myStates, topicLabels } from "../../../lib/support.ts";
import { AddFiles, filesWait, Secret, useAddedFiles } from "../Files.tsx";
import { Talk } from "./Talk.tsx";

/** One question with its answers, for whoever asked (ADR-0054 and ADR-0082). */
export function Question({ id }: { id: string }) {
  const { data, error, refetch } = useQuery(
    HelpService.method.readMyTicket,
    { id },
    { refetchInterval: (q) => (filesWait(q.state.data?.messages) ? 5000 : 30_000) },
  );
  const queries = useQueryClient();
  const me = useCurrentUser().data?.user?.name ?? "";
  const host = useQuery(HelpService.method.readHelp, {}, { retry: false }).data?.host ?? "";
  const t = data?.ticket;
  if (!t) {
    return (
      <div className="flex flex-col gap-6">
        <PageHead title="A question" back={<Link to="/panel/help">Help</Link>} />
        {error ? (
          <Notice tone="danger">{errorMessage(error)}</Notice>
        ) : (
          <p className="text-fg-muted">Loading…</p>
        )}
      </div>
    );
  }
  const changed = async () => {
    await queries.invalidateQueries({ refetchType: "none" });
    await refetch();
  };
  const answers = data.messages.filter((m) => m.fromHost).map((m) => m.text);
  return (
    <div className="flex flex-col gap-6">
      <PageHead
        title={t.subject}
        back={<Link to="/panel/help">Help</Link>}
        status={<Badge tone={myStates[t.state].tone}>{myStates[t.state].label}</Badge>}
      />
      <Columns
        beside={
          <>
            <About ticket={t} follows={data.follows} passedFrom={data.passedFrom} />
            <FromAnswer projectId={t.projectId} texts={answers} />
          </>
        }
      >
        <Talk messages={data.messages} me={me} host={host} />
        {t.state === TicketState.CLOSED && !t.rated && <Rate id={t.id} onDone={changed} />}
        {t.rated && (
          <p className="text-sm text-fg-muted">Thank you for saying whether it helped.</p>
        )}
        <Answer key={t.id} ticket={t} onDone={changed} />
      </Columns>
    </div>
  );
}

/** What it is about, who can read it, and which other one it belongs to. */
function About({
  ticket: t,
  follows,
  passedFrom,
}: {
  ticket: MyTicket;
  follows?: TicketName;
  passedFrom?: TicketName;
}) {
  const who = [t.mine ? "You" : t.askedBy, t.customer && `the owners of ${t.customer}`]
    .filter(Boolean)
    .join(", ");
  return (
    <Card title="What it is about">
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2.5 text-sm [&_dd]:text-end [&_dd]:[overflow-wrap:anywhere] [&_dt]:text-fg-muted">
        {t.about && (
          <>
            <dt>About</dt>
            <dd>
              {t.projectId ? (
                <Link
                  to={projectPath}
                  params={sectionParams(t.projectId, "overview")}
                  className={textLink}
                >
                  {t.about}
                </Link>
              ) : (
                t.about
              )}
            </dd>
          </>
        )}
        <dt>Kind</dt>
        <dd>{topicLabels[t.topic]}</dd>
        {t.createdAt && (
          <>
            <dt>Asked</dt>
            <dd>{atWhen(timestampDate(t.createdAt))}</dd>
          </>
        )}
        <dt>Who can read it</dt>
        <dd>{who}, and your host</dd>
        <dt>Number</dt>
        <dd>{t.number}</dd>
      </dl>
      {passedFrom && (
        <p className="mt-4 text-sm">
          You ask your host here about{" "}
          <Link
            to="/console/support/$ticketId"
            params={{ ticketId: passedFrom.id }}
            className={textLink}
          >
            {passedFrom.number}
          </Link>
          , from a customer of yours. They do not read this.
        </p>
      )}
      {follows && (
        <p className="mt-4 text-sm">
          It goes on from{" "}
          <Link to="/panel/help/$ticketId" params={{ ticketId: follows.id }} className={textLink}>
            {follows.number}
          </Link>
          .
        </p>
      )}
    </Card>
  );
}

/** What the host has named in an answer, a click away. */
function FromAnswer({ projectId, texts }: { projectId: string; texts: string[] }) {
  const me = useCurrentUser().data;
  const pays = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const project = useQuery(HostingService.method.listAccounts, {}).data?.accounts.find(
    (a) => a.id === projectId,
  );
  const canManage = project?.permissions.includes(Permission.HostingManage) ?? false;
  const named = namedIn(texts, [
    ...ownDoings({
      asks: false,
      pays: pays && customersWith(me, Permission.BillingManage).length > 0,
      invites: customersWith(me, Permission.PeopleManage).length > 0,
    }),
    ...(projectId ? projectDoings(projectId, { canManage }) : []),
  ]);
  if (named.length === 0) return null;
  return (
    <Card title="From the answer">
      <ul aria-label="From the answer" className="-my-3 divide-y divide-line text-sm">
        {named.map((e) => (
          <li key={e.id}>
            <Link
              to={e.to ?? "/panel"}
              state={{ asked: e.asked }}
              className="group flex items-center gap-3 rounded-md py-3 focus-visible:outline-2 focus-visible:outline-focus"
            >
              <e.icon aria-hidden size={20} className="shrink-0 text-fg-muted" />
              <span className="min-w-0 flex-1 font-medium group-hover:underline">{e.label}</span>
              <ChevronRight
                aria-hidden
                size={18}
                className="shrink-0 text-fg-muted rtl:rotate-180"
              />
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Answer({ ticket: t, onDone }: { ticket: MyTicket; onDone: () => Promise<void> }) {
  const client = createClient(HelpService, useTransport());
  const navigate = useNavigate();
  const [text, setText] = useState("");
  const [secret, setSecret] = useState("");
  const added = useAddedFiles();
  const [busy, setBusy] = useState<"answer" | "close">();
  const [error, setError] = useState<string>();
  const closed = t.state === TicketState.CLOSED;

  async function run(what: "answer" | "close", action: () => Promise<unknown>) {
    if (busy) return;
    setBusy(what);
    setError(undefined);
    try {
      await action();
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  const answer = (event: FormEvent) => {
    event.preventDefault();
    void run("answer", async () => {
      const { id } = await client.answerMyTicket({
        id: t.id,
        text,
        fileIds: added.ids,
        secret,
      });
      setText("");
      setSecret("");
      added.clear();
      // After a long time, a new one has begun.
      if (id !== t.id) await navigate({ to: "/panel/help/$ticketId", params: { ticketId: id } });
    });
  };
  return (
    <form
      aria-label="Write something"
      onSubmit={answer}
      className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-4 sm:p-5"
    >
      <TextArea
        label={closed ? "Is it not done yet?" : "Your answer"}
        hint={
          closed
            ? "Write what is missing, and it goes on. Write no passwords here."
            : "Write no passwords here."
        }
        required
        rows={4}
        maxLength={20_000}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onPaste={added.paste}
      />
      <div className="flex flex-wrap items-start gap-3">
        <AddFiles added={added} />
        <Secret value={secret} onChange={setSecret} />
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Button
          type="submit"
          size="md"
          variant="primary"
          busy={busy === "answer"}
          disabled={!!added.coming}
        >
          Send
        </Button>
        {!closed && (
          <Button
            size="md"
            variant="ghost"
            busy={busy === "close"}
            onClick={() => void run("close", () => client.closeMyTicket({ id: t.id }))}
          >
            It is solved
          </Button>
        )}
      </div>
    </form>
  );
}

/** Whether it has helped: asked once. */
function Rate({ id, onDone }: { id: string; onDone: () => Promise<void> }) {
  const client = createClient(HelpService, useTransport());
  const [helped, setHelped] = useState<boolean>();
  const [why, setWhy] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function send(event: FormEvent) {
    event.preventDefault();
    if (busy || helped === undefined) return;
    setBusy(true);
    setError(undefined);
    try {
      await client.rateMyTicket({ id, helped, why });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Card title="Did that help?">
      <form aria-label="Did that help?" onSubmit={send} className="flex flex-col gap-3">
        <SegmentedControl
          legend="Did that help?"
          hideLegend
          name="helped"
          value={helped === undefined ? "" : helped ? "yes" : "no"}
          onChange={(v) => setHelped(v === "yes")}
          options={[
            { value: "yes", label: "Yes" },
            { value: "no", label: "No" },
          ]}
        />
        {helped !== undefined && (
          <>
            <TextArea
              label={
                helped
                  ? "What was good? You can leave it empty."
                  : "What was missing? You can leave it empty."
              }
              rows={3}
              maxLength={1000}
              value={why}
              onChange={(e) => setWhy(e.target.value)}
            />
            <div>
              <Button type="submit" variant="primary" busy={busy}>
                Say so
              </Button>
            </div>
          </>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Card>
  );
}
