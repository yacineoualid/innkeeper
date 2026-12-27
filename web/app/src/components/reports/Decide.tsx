// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type Report,
  ReportKind,
  ReportOutcome,
  ReportService,
  SuspensionFound,
  SuspensionGround,
} from "@innkeeper/api";
import { Button, Checkbox, Notice, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import {
  checkGrounds,
  GroundsFields,
  type GroundsProblems,
  groundsFrom,
} from "../hosting/Grounds.tsx";
import { useStepUp } from "../StepUp.tsx";

const words = {
  [ReportOutcome.SUSPENDED]: {
    about: "Whoever sent the report hears that what they reported is suspended.",
    button: "Suspend, and answer",
  },
  [ReportOutcome.DEALT_WITH]: {
    about:
      "Such as when the customer has removed it, or you did. Whoever sent the report hears that it is removed or put right.",
    button: "It is dealt with",
  },
  [ReportOutcome.NOTHING]: {
    about: "Whoever sent the report hears that you found nothing on which you have to act.",
    button: "There is nothing to do",
  },
} as const;

/** Ends a report, and suspends projects in the same step if that is what comes of it. */
export function Decide({
  report: r,
  outcome,
  onCancel,
  onDone,
}: {
  report: Report;
  outcome: Exclude<ReportOutcome, ReportOutcome.UNSPECIFIED>;
  onCancel: () => void;
  onDone: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const running = r.projects.filter((p) => p.id && !p.suspended);
  // Of several, somebody has to say which.
  const [chosen, setChosen] = useState(() =>
    running.length === 1 ? running.map((p) => p.id) : [],
  );
  const [grounds, setGrounds] = useState(() => ({
    ...groundsFrom(),
    ground:
      r.kind === ReportKind.OTHER || r.kind === ReportKind.ATTACK
        ? (SuspensionGround.TERMS as const)
        : (SuspensionGround.LAW as const),
    found: SuspensionFound.REPORTED as const,
  }));
  const [reason, setReason] = useState("");
  const [note, setNote] = useState("");
  // Nothing of a suspended project is left to report. Otherwise, the others can be about
  // something else in it.
  const [others, setOthers] = useState(outcome === ReportOutcome.SUSPENDED);
  const [problems, setProblems] = useState<
    GroundsProblems & { reason?: string; projects?: string }
  >({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const suspends = outcome === ReportOutcome.SUSPENDED && running.length > 0;
  const more = Math.max(0, ...r.projects.map((p) => p.waiting));
  const offersMore = outcome !== ReportOutcome.NOTHING && more > 0;
  const w = words[outcome];

  async function submit(event: FormEvent) {
    event.preventDefault();
    const wrong: typeof problems = {};
    if (suspends) {
      if (chosen.length === 0 && !r.projects.some((p) => p.suspended)) {
        wrong.projects = "Choose at least one.";
      }
      if (chosen.length > 0) {
        Object.assign(wrong, checkGrounds(grounds));
        if (!reason.trim()) wrong.reason = "Say what happened, for its people to read.";
      }
    }
    setProblems(wrong);
    if (Object.keys(wrong).length > 0) return;
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() =>
        createClient(ReportService, transport).decideReport({
          id: r.id,
          outcome,
          note,
          othersToo: offersMore && others,
          ...(suspends && chosen.length > 0 ? { suspendProjectIds: chosen, reason, grounds } : {}),
        }),
      );
      await queries.invalidateQueries();
      await onDone();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={`Decide about ${r.number}`}
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-4 rounded-md border border-line p-4"
    >
      <p>{w.about}</p>
      {suspends && (
        <>
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-2 font-medium">What to suspend</legend>
            {running.map((p) => (
              <Checkbox
                key={p.id}
                label={p.customerName ? `${p.name} of ${p.customerName}` : p.name}
                checked={chosen.includes(p.id)}
                onChange={(e) =>
                  setChosen((c) =>
                    e.target.checked ? [...c, p.id] : c.filter((one) => one !== p.id),
                  )
                }
              />
            ))}
            {problems.projects && (
              <p role="alert" className="text-danger-fg">
                {problems.projects}
              </p>
            )}
          </fieldset>
          {chosen.length > 0 && (
            <GroundsFields
              name={r.id}
              value={grounds}
              problems={problems}
              onChange={(g) => setGrounds(g as typeof grounds)}
            >
              <TextArea
                label="What happened"
                hint="The project’s people read this. Say what is there, and where, and not who reported it."
                rows={3}
                maxLength={1000}
                error={problems.reason}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </GroundsFields>
          )}
        </>
      )}
      {r.email ? (
        <TextArea
          label="Something to add for whoever sent it"
          hint={`If you like${r.language === "de" ? ", in German: that is what they read" : ""}. Say nothing about the customer that is not public.`}
          rows={2}
          maxLength={2000}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
      ) : (
        <p className="text-fg-muted">They left no email address, so nobody gets an answer.</p>
      )}
      {offersMore && (
        <Checkbox
          label={
            more === 1
              ? "The same for the other report about it that waits"
              : `The same for the ${more} other reports about it that wait`
          }
          checked={others}
          onChange={(e) => setOthers(e.target.checked)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant={suspends ? "danger" : "primary"} busy={busy}>
          {suspends || outcome !== ReportOutcome.SUSPENDED ? w.button : "Answer that it is"}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
