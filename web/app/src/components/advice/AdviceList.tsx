// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Advice,
  AdviceGrade,
  AdviceService,
  AiService,
  type ExplainedAdvice,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  buttonClasses,
  Card,
  Dialog,
  DialogClose,
  Field,
  Notice,
  Skeleton,
  type Tone,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

const grades: Record<AdviceGrade, { label: string; tone: Tone }> = {
  [AdviceGrade.UNSPECIFIED]: { label: "Look at it", tone: "neutral" },
  [AdviceGrade.NOW]: { label: "Now", tone: "danger" },
  [AdviceGrade.SOON]: { label: "Soon", tone: "warning" },
  [AdviceGrade.BETTER]: { label: "Better", tone: "info" },
};

/**
 * What is not right anywhere, for the staff (ADR-0041). Where there is a language model, it
 * can put the list in order, and say why (ADR-0042, decision 14).
 */
export function ConsoleAdvice({
  canManage,
  canExplain = false,
}: {
  canManage: boolean;
  canExplain?: boolean;
}) {
  const transport = useTransport();
  const { data, error, refetch } = useQuery(AdviceService.method.listAdvice, {}, { staleTime: 0 });
  const kept = useQuery(
    AiService.method.getExplainedAdvice,
    {},
    { enabled: canExplain, staleTime: 0 },
  );
  const client = () => createClient(AdviceService, transport);
  const explained = canExplain ? kept.data?.explained : undefined;
  return (
    <AdviceItems
      explained={explained}
      above={
        canExplain &&
        data?.advice.some((a) => !a.putAway) && (
          <Explain explained={explained} done={async () => void (await kept.refetch())} />
        )
      }
      name="Advice"
      advice={data?.advice}
      error={error}
      none="Nothing. All that Innkeeper looks at is as it should be."
      // What is about a project is put away there, by those who look after it.
      canPutAway={(a) => canManage && !a.projectId}
      putAway={async (a, reason) => {
        await client().putAdviceAway({ id: a.id, reason });
        await refetch();
      }}
      takeBack={async (a) => {
        await client().takeAdviceBack({ id: a.id });
        await refetch();
      }}
    />
  );
}

/** Has the model put the advice in order. */
function Explain({
  explained,
  done,
}: {
  explained: ExplainedAdvice | undefined;
  done: () => Promise<void>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(AiService, transport).explainAdvice({});
      await done();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-line bg-canvas p-4 text-sm">
      {explained ? (
        <>
          <p className="break-words">{explained.summary}</p>
          <p className="text-fg-muted">
            {explained.model} put the list in this order, and wrote what stands under “Here”
            {explained.at && ` on ${formatTime(explained.at)}`}. It can be wrong.
          </p>
        </>
      ) : (
        <p className="text-fg-muted">
          The AI can put this list in order, and say what hangs together. It gets the list and the
          open alerts, without secrets and addresses.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button busy={busy} onClick={() => void run()}>
          {explained ? "Explain again" : "Explain, and put in order"}
        </Button>
      </div>
    </div>
  );
}

/** What is not right in a project. */
export function ProjectAdviceCard({
  projectId,
  canManage,
}: {
  projectId: string;
  canManage: boolean;
}) {
  const transport = useTransport();
  const { data, error, refetch } = useQuery(
    AdviceService.method.listProjectAdvice,
    { projectId },
    { staleTime: 0 },
  );
  const client = () => createClient(AdviceService, transport);
  return (
    <Card title="Advice">
      <AdviceItems
        name="Advice for the project"
        advice={data?.advice}
        error={error}
        none="Nothing. All that Innkeeper looks at in this project is as it should be."
        inProject
        canPutAway={() => canManage}
        putAway={async (a, reason) => {
          await client().putProjectAdviceAway({ projectId, adviceId: a.id, reason });
          await refetch();
        }}
        takeBack={async (a) => {
          await client().takeProjectAdviceBack({ projectId, adviceId: a.id });
          await refetch();
        }}
      />
    </Card>
  );
}

/** The most pressing advice, on the console's first page. */
export function AdviceCard() {
  const { data, error } = useQuery(AdviceService.method.listAdvice);
  const open = data?.advice.filter((a) => !a.putAway) ?? [];
  return (
    <Card title="Advice">
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <Skeleton className="h-16" />}
        {data && open.length === 0 && (
          <p className="text-fg-muted">All that Innkeeper looks at is as it should be.</p>
        )}
        {open.length > 0 && (
          <ul aria-label="The most pressing advice" className="flex flex-col gap-2">
            {open.slice(0, 3).map((a) => (
              <li key={a.id} className="flex items-start gap-2">
                <Grade grade={a.grade} />
                <span className="min-w-0 break-words">
                  {a.title}
                  <About advice={a} />
                </span>
              </li>
            ))}
          </ul>
        )}
        {open.length > 0 && (
          <p>
            <Link to="/console/advice" className="underline underline-offset-4">
              {open.length === 1 ? "What to do about it" : `What to do about all ${open.length}`}
            </Link>
          </p>
        )}
      </div>
    </Card>
  );
}

function Grade({ grade }: { grade: AdviceGrade }) {
  const g = grades[grade] ?? grades[AdviceGrade.UNSPECIFIED];
  return <Badge tone={g.tone}>{g.label}</Badge>;
}

/** What an entry is about, if not Innkeeper itself. */
function About({ advice: a }: { advice: Advice }) {
  const name = a.projectName ? `the project ${a.projectName}` : a.serverName;
  return name ? <span className="text-fg-muted"> · {name}</span> : null;
}

function AdviceItems({
  name,
  advice,
  error,
  none,
  inProject = false,
  explained,
  above,
  canPutAway,
  putAway,
  takeBack,
}: {
  name: string;
  advice: Advice[] | undefined;
  error: unknown;
  none: string;
  inProject?: boolean;
  /** The order that a model put it in, and why. */
  explained?: ExplainedAdvice | undefined;
  above?: ReactNode;
  canPutAway: (a: Advice) => boolean;
  putAway: (a: Advice, reason: string) => Promise<void>;
  takeBack: (a: Advice) => Promise<void>;
}) {
  const [asked, setAsked] = useState<Advice>();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<string>();
  const heading = useId();

  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!advice) return <Skeleton className="h-24" />;
  const place = new Map(explained?.entries.map((e, i) => [e.adviceId, { at: i, why: e.why }]));
  const last = place.size;
  const open = advice
    .filter((a) => !a.putAway)
    .sort((a, b) => (place.get(a.id)?.at ?? last) - (place.get(b.id)?.at ?? last));
  const away = advice.filter((a) => a.putAway);

  async function act(a: Advice, what: () => Promise<void>) {
    setBusy(a.id);
    setFailed(undefined);
    try {
      await what();
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {failed && (
        <Notice tone="danger" title="That did not work">
          {failed}
        </Notice>
      )}
      {above}
      {open.length === 0 && <p className="text-fg-muted">{none}</p>}
      {open.length > 0 && (
        <ul aria-label={name} className="divide-y divide-line">
          {open.map((a) => (
            <li key={a.id} className="flex flex-col gap-2 py-4 first:pt-0 last:pb-0">
              <p className="flex flex-wrap items-center gap-2">
                <Grade grade={a.grade} />
                <span className="font-medium break-words">
                  {a.title}
                  {!inProject && <About advice={a} />}
                </span>
              </p>
              <p className="text-fg-muted">{a.why}</p>
              {a.details.length > 0 && (
                <ul className="list-disc pl-5 text-sm">
                  {a.details.map((d) => (
                    <li key={d} className="break-all">
                      {d}
                    </li>
                  ))}
                </ul>
              )}
              <p>{a.what}</p>
              {place.get(a.id)?.why && (
                <p className="border-s-2 border-line-strong ps-3 text-sm break-words">
                  <span className="font-medium">Here: </span>
                  {place.get(a.id)?.why}
                </p>
              )}
              <div className="flex flex-wrap gap-2">
                {a.link && (
                  <Link
                    to={a.link}
                    aria-label={`Go there: ${a.title}`}
                    className={buttonClasses({ size: "sm" })}
                  >
                    Go there
                  </Link>
                )}
                {canPutAway(a) && (
                  <Button
                    variant="ghost"
                    aria-label={`Not for us: ${a.title}`}
                    busy={busy === a.id}
                    disabled={busy !== undefined}
                    onClick={() => {
                      setReason("");
                      setAsked(a);
                    }}
                  >
                    Not for us
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {away.length > 0 && (
        <section
          aria-labelledby={heading}
          className="flex flex-col gap-2 border-t border-line pt-4"
        >
          <h3 id={heading} className="font-medium">
            Put away
          </h3>
          <ul className="divide-y divide-line text-sm">
            {away.map((a) => (
              <li key={a.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
                <span className="flex min-w-48 flex-1 flex-col">
                  <span className="break-words">
                    {a.title}
                    {!inProject && <About advice={a} />}
                  </span>
                  <span className="text-xs text-fg-muted">
                    {a.putAway?.by || "Somebody"}, {a.putAway?.at && formatTime(a.putAway.at)}
                    {a.putAway?.reason && `: ${a.putAway.reason}`}
                  </span>
                </span>
                {canPutAway(a) && (
                  <Button
                    aria-label={`On the list again: ${a.title}`}
                    busy={busy === a.id}
                    disabled={busy !== undefined}
                    onClick={() => void act(a, () => takeBack(a))}
                  >
                    On the list again
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
      <Dialog
        open={asked !== undefined}
        onOpenChange={(o) => !o && setAsked(undefined)}
        title="Put this away?"
        description="It is off the list for everybody, for a year or until it gets worse."
        footer={
          <>
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
            <Button
              variant="primary"
              onClick={() => {
                const a = asked;
                setAsked(undefined);
                if (a) void act(a, () => putAway(a, reason));
              }}
            >
              Put it away
            </Button>
          </>
        }
      >
        <Field
          label="Why (optional)"
          hint="So that somebody else knows next year."
          maxLength={500}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
      </Dialog>
    </div>
  );
}
