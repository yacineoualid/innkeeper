// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Advice, AdviceService, AiService, type ExplainedAdvice } from "@innkeeper/api";
import {
  Badge,
  Button,
  buttonClasses,
  Card,
  Checks,
  Columns,
  Dialog,
  DialogClose,
  Field,
  Notice,
  PageHead,
  SegmentedControl,
  Skeleton,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { describeGrade, howAdviceIs, inOrder, isOf, type Of, wayTo } from "../../lib/advice.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { linkOf } from "../../lib/needs.ts";
import { About } from "./AdviceCard.tsx";

/** So many are shown at first, and with each more. */
const page = 20;

const of: { value: Of; label: string }[] = [
  { value: "all", label: "All" },
  { value: "own", label: "Innkeeper" },
  { value: "servers", label: "Servers" },
  { value: "projects", label: "Projects" },
];

/**
 * What is not right anywhere, and what is as it should be, for the staff (ADR-0041, ADR-0085). Where there is a
 * language model, it can put the list in order, and say why (ADR-0042, decision 14).
 */
export function AdvicePage({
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
  const [which, setWhich] = useState<Of>("all");
  const [most, setMost] = useState(page);
  const [asked, setAsked] = useState<Advice>();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<string>();

  const explained = canExplain ? kept.data?.explained : undefined;
  const all = inOrder(data?.advice ?? [], explained);
  const away = data?.advice.filter((a) => a.putAway) ?? [];
  const kinds = of.map((k) => ({
    ...k,
    n: all.filter(({ advice }) => isOf(advice, k.value)).length,
  }));
  // Among few, nobody has to choose.
  const choose = all.length > 6 && kinds.filter((k) => k.n > 0).length > 2;
  const list = choose ? all.filter(({ advice }) => isOf(advice, which)) : all;
  // What is about a project is put away there, by those who look after it.
  const canPutAway = (a: Advice) => canManage && !a.projectId;
  const client = createClient(AdviceService, transport);

  async function act(a: Advice, what: () => Promise<unknown>) {
    setBusy(a.id);
    setFailed(undefined);
    try {
      await what();
      await refetch();
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Advice">{data && howAdviceIs(all.map((x) => x.advice))}</PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {failed && (
        <Notice tone="danger" title="That did not work">
          {failed}
        </Notice>
      )}
      {!data && !error && <Skeleton className="h-64" />}
      {data && (
        <Columns
          beside={
            <>
              {canExplain && all.length > 0 && (
                <Explain explained={explained} done={async () => void (await kept.refetch())} />
              )}
              {data.inOrder.length > 0 && (
                <Card title="What is as it should be">
                  <Checks
                    label="What is as it should be"
                    checks={data.inOrder.map((text) => ({ id: text, state: "good", title: text }))}
                  />
                </Card>
              )}
              {away.length > 0 && (
                <Card title="Put away">
                  <ul aria-label="Put away" className="divide-y divide-line">
                    {away.map((a) => (
                      <li key={a.id} className="flex flex-col items-start gap-2 py-3 first:pt-0">
                        <div>
                          <p className="font-medium [overflow-wrap:anywhere]">
                            {a.title}
                            <About advice={a} />
                          </p>
                          <p className="text-fg-muted [overflow-wrap:anywhere]">
                            {a.putAway?.by || "Somebody"}
                            {a.putAway?.at && `, ${formatDate(a.putAway.at)}`}
                            {a.putAway?.reason && `: ${a.putAway.reason}`}
                          </p>
                        </div>
                        {canPutAway(a) && (
                          <Button
                            size="sm"
                            aria-label={`On the list again: ${a.title}`}
                            busy={busy === a.id}
                            disabled={busy !== undefined}
                            onClick={() => void act(a, () => client.takeAdviceBack({ id: a.id }))}
                          >
                            On the list again
                          </Button>
                        )}
                      </li>
                    ))}
                  </ul>
                </Card>
              )}
            </>
          }
        >
          {choose && (
            <SegmentedControl
              legend="What it is about"
              hideLegend
              name="about"
              value={which}
              onChange={(v) => {
                setWhich(v);
                setMost(page);
              }}
              options={kinds
                .filter((k) => k.n > 0)
                .map(({ value, label, n }) => ({
                  value,
                  label,
                  aside: <span className="font-normal text-fg-muted tabular-nums">{n}</span>,
                }))}
            />
          )}
          {all.length === 0 && (
            <p className="rounded-xl border border-line bg-surface p-5 text-fg-muted">
              There is nothing to do. What Innkeeper looked at stands beside this.
            </p>
          )}
          {list.length > 0 && (
            <ul aria-label="Advice" className="flex flex-col gap-3.5">
              {list.slice(0, most).map(({ advice, here }) => (
                <One
                  key={advice.id}
                  advice={advice}
                  here={here}
                  busy={busy !== undefined}
                  onPutAway={
                    canPutAway(advice)
                      ? () => {
                          setReason("");
                          setAsked(advice);
                        }
                      : undefined
                  }
                />
              ))}
            </ul>
          )}
          {list.length > most && (
            <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-fg-muted">
              <p>
                {most} of {list.length}, the most pressing first
              </p>
              <Button onClick={() => setMost(most + page)}>
                Show {Math.min(page, list.length - most)} more
              </Button>
            </div>
          )}
        </Columns>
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
                if (a) void act(a, () => client.putAdviceAway({ id: a.id, reason }));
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

/** So many single things stand there at once. */
const few = 4;

function One({
  advice: a,
  here,
  busy,
  onPutAway,
}: {
  advice: Advice;
  /** What the model says of it. */
  here: string;
  busy: boolean;
  onPutAway: (() => void) | undefined;
}) {
  const grade = describeGrade(a.grade);
  const things = (list: string[]) => (
    <ul className="list-disc ps-5">
      {list.map((d) => (
        <li key={d} className="break-all">
          {d}
        </li>
      ))}
    </ul>
  );
  return (
    <li className="flex flex-col gap-2 rounded-xl border border-line bg-surface p-5 text-sm">
      <div className="flex items-start justify-between gap-4">
        <h2 className="text-base font-semibold [overflow-wrap:anywhere]">
          {a.title}
          <About advice={a} />
        </h2>
        <Badge tone={grade.tone}>{grade.label}</Badge>
      </div>
      <p className="text-fg-muted">{a.why}</p>
      {a.details.length > 0 && things(a.details.slice(0, few))}
      {a.details.length > few && (
        <details>
          <summary className="w-fit cursor-pointer rounded-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
            {a.details.length - few} more
          </summary>
          <div className="pt-2">{things(a.details.slice(few))}</div>
        </details>
      )}
      <p>{a.what}</p>
      {here && (
        <p className="border-s-2 border-line-strong ps-3 break-words">
          <span className="font-medium">Here: </span>
          {here}
        </p>
      )}
      {(a.link || onPutAway) && (
        <div className="flex flex-wrap gap-2 pt-1">
          {a.link && (
            <Link
              {...linkOf(a.link)}
              aria-label={`${wayTo(a)}: ${a.title}`}
              className={buttonClasses()}
            >
              {wayTo(a)}
            </Link>
          )}
          {onPutAway && (
            <Button
              variant="ghost"
              aria-label={`Not for us… ${a.title}`}
              disabled={busy}
              onClick={onPutAway}
            >
              Not for us…
            </Button>
          )}
        </div>
      )}
    </li>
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
    <Card title={explained ? "What the AI says" : "In what order?"}>
      <div className="flex flex-col items-start gap-3">
        {explained ? (
          <>
            <p className="break-words">{explained.summary}</p>
            <p className="text-fg-muted">
              {explained.model} put the list in this order, and wrote what stands under “Here”
              {explained.at && ` on ${formatTime(explained.at)}`}. It can be wrong.
            </p>
          </>
        ) : (
          <p>
            The AI can put this in order, and say what hangs together. It gets this list and the
            open alerts, without secrets and addresses.
          </p>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        <Button busy={busy} onClick={() => void run()}>
          {explained ? "Put it in order again" : "Put it in order"}
        </Button>
      </div>
    </Card>
  );
}
