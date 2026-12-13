// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type FinishSetupResponse,
  type Setup,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
  type SetupStep,
} from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  firstOpenPage,
  nextPage,
  previousPage,
  profileName,
  REVIEW,
  stepTitle,
  summarise,
  type WizardPage,
  withDefaults,
  wizardSteps,
} from "../../lib/setup.ts";
import { Badge } from "../Badge.tsx";
import { Button, Notice, PrimaryButton } from "../Form.tsx";
import { type SecretsDraft, StepFields } from "./Steps.tsx";

/**
 * The signed-in part of the setup wizard (ADR-0014). Each step saves when
 * the administrator continues, so the wizard resumes where it was left.
 */
export function Wizard({ email }: { email: string }) {
  const { data, error, isPending } = useQuery(SetupService.method.getSetup);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data.setup) return <p className="text-fg-muted">Loading…</p>;
  return <WizardForm initial={data.setup} email={email} />;
}

function WizardForm({ initial, email }: { initial: Setup; email: string }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const [setup, setSetup] = useState(initial);
  const [answers, setAnswers] = useState(() =>
    withDefaults(initial.answers ?? create(SetupAnswersSchema), initial, email),
  );
  const [page, setPage] = useState<WizardPage>(() =>
    initial.finishedAt ? REVIEW : firstOpenPage(answers),
  );
  const [secrets, setSecrets] = useState<SecretsDraft>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [finished, setFinished] = useState<FinishSetupResponse>();

  function update(change: (a: SetupAnswers) => void) {
    setAnswers((prev) => {
      const next = clone(SetupAnswersSchema, prev);
      change(next);
      return next;
    });
  }

  // Moving to a step puts focus on its heading, so keyboard and screen
  // reader users start at the top of it.
  function go(to: WizardPage) {
    setError(undefined);
    setPage(to);
    requestAnimationFrame(() => document.getElementById("setup-step-title")?.focus());
  }

  async function save(step: SetupStep | undefined, then: WizardPage) {
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(SetupService, transport).saveSetup({
        answers,
        secrets,
        step,
      });
      if (res.setup) {
        setSetup(res.setup);
        setAnswers(withDefaults(res.setup.answers ?? answers, res.setup, email));
      }
      setSecrets({});
      void queryClient.invalidateQueries();
      go(then);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function finish() {
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(SetupService, transport).finishSetup({});
      if (res.setup) setSetup(res.setup);
      setFinished(res);
      void queryClient.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (finished) return <Finished result={finished} />;

  const steps = wizardSteps(answers);
  const done = setup.answers?.done ?? [];
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (page !== REVIEW) void save(page, nextPage(answers, page));
  };
  const back = previousPage(answers, page);

  return (
    <div className="flex flex-col gap-6 lg:flex-row">
      <nav aria-label="Setup steps" className="lg:w-60 lg:shrink-0">
        <ol className="flex flex-wrap gap-1 lg:flex-col">
          {[...steps, REVIEW as WizardPage].map((s, i) => {
            const current = s === page;
            const complete = s !== REVIEW && done.includes(s);
            return (
              <li key={s}>
                <button
                  type="button"
                  onClick={() => go(s)}
                  aria-current={current ? "step" : undefined}
                  className={`flex w-full items-center gap-2 rounded-md px-3 py-1.5 text-left text-sm focus-visible:outline-2 focus-visible:outline-focus ${
                    current ? "bg-primary text-on-primary" : "text-fg-muted hover:bg-surface"
                  }`}
                >
                  <span aria-hidden className="w-5 text-center">
                    {complete ? <Check size={14} className="inline" /> : i + 1}
                  </span>
                  {stepTitle(s)}
                  {complete && <span className="sr-only">, done</span>}
                </button>
              </li>
            );
          })}
        </ol>
      </nav>

      <form
        onSubmit={onSubmit}
        className="flex min-w-0 flex-1 flex-col gap-5 rounded-xl border border-line bg-surface p-5 sm:p-6"
        aria-labelledby="setup-step-title"
      >
        <h2 id="setup-step-title" tabIndex={-1} className="text-xl font-semibold outline-none">
          {stepTitle(page)}
        </h2>
        {page === REVIEW ? (
          <Review setup={setup} answers={answers} onEdit={go} />
        ) : (
          <StepFields
            step={page}
            answers={answers}
            update={update}
            setup={setup}
            secrets={secrets}
            setSecrets={setSecrets}
          />
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
          {back !== undefined && (
            <Button onClick={() => go(back)} disabled={busy}>
              Back
            </Button>
          )}
          <div className="ml-auto">
            {page === REVIEW ? (
              !setup.finishedAt && (
                <PrimaryButton
                  type="button"
                  busy={busy}
                  disabled={setup.issues.length > 0}
                  onClick={() => void finish()}
                >
                  Finish setup
                </PrimaryButton>
              )
            ) : (
              <PrimaryButton busy={busy}>Save and continue</PrimaryButton>
            )}
          </div>
        </div>
      </form>
    </div>
  );
}

function Review({
  setup,
  answers,
  onEdit,
}: {
  setup: Setup;
  answers: SetupAnswers;
  onEdit: (step: WizardPage) => void;
}) {
  // The review shows what is stored, not unsaved edits.
  const stored = setup.answers ?? answers;
  return (
    <div className="flex flex-col gap-5">
      {setup.finishedAt ? (
        <Notice tone="info">
          Setup is finished. Change the other answers in{" "}
          <Link to="/console/settings" className="underline underline-offset-4">
            Settings
          </Link>
          .
        </Notice>
      ) : setup.issues.length > 0 ? (
        <Notice tone="warning">
          <p>Setup needs these answers before it can finish:</p>
          <ul className="mt-1 list-disc pl-5">
            {setup.issues.map((i) => (
              <li key={`${i.step}-${i.message}`}>
                <button
                  type="button"
                  onClick={() => onEdit(i.step)}
                  className="text-left underline underline-offset-4"
                >
                  {stepTitle(i.step)}
                </button>
                : {i.message}
              </li>
            ))}
          </ul>
        </Notice>
      ) : (
        <p className="text-sm text-fg-muted">
          Check the answers, then finish. The profile, the purpose and this server's roles are fixed
          once setup is finished; the rest can change in Settings.
        </p>
      )}
      <p className="text-sm">
        Profile: <strong>{profileName(setup.profile)}</strong>
      </p>
      {wizardSteps(stored).map((step) => (
        <section key={step} className="flex flex-col gap-2 border-t border-line pt-3">
          <div className="flex items-center justify-between gap-3">
            <h3 className="font-medium">{stepTitle(step)}</h3>
            {!setup.finishedAt && (
              <Button onClick={() => onEdit(step)} aria-label={`Change ${stepTitle(step)}`}>
                Change
              </Button>
            )}
          </div>
          <dl className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
            {summarise(step, stored, setup.secrets).map(([term, value]) => (
              <div key={term} className="contents">
                <dt className="text-fg-muted">{term}</dt>
                <dd className="break-words">{value}</dd>
              </div>
            ))}
          </dl>
        </section>
      ))}
    </div>
  );
}

function Finished({ result }: { result: FinishSetupResponse }) {
  return (
    <div className="flex flex-col gap-5 rounded-xl border border-line bg-surface p-5 sm:p-6">
      <h2 className="text-xl font-semibold">Setup is finished</h2>
      <p className="text-fg-muted">
        Profile: <strong className="text-fg">{profileName(result.setup?.profile ?? 0)}</strong>.
        Here is what was applied now, and what later milestones will do with your answers.
      </p>
      <ul className="flex flex-col gap-3">
        {result.items.map((it) => (
          <li key={it.title} className="flex flex-col gap-1 rounded-md border border-line p-3">
            <div className="flex items-center gap-2">
              <Badge tone={it.applied ? "success" : "neutral"}>
                {it.applied ? "Applied" : "Later"}
              </Badge>
              <span className="font-medium">{it.title}</span>
            </div>
            <p className="text-sm text-fg-muted">{it.detail}</p>
          </li>
        ))}
      </ul>
      <div>
        <Link
          to="/console"
          className="inline-flex rounded-md bg-primary px-4 py-2.5 font-medium text-on-primary hover:bg-primary-hover"
        >
          Go to the overview
        </Link>
      </div>
    </div>
  );
}
