// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Setup,
  type SetupAnswers,
  SetupAnswersSchema,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import { Button, Notice, Skeleton } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check } from "lucide-react";
import { type FormEvent, type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  answerTo,
  canWait,
  hasPlace,
  isAnswered,
  leaveOpen,
  type Question,
  questionsOf,
  questionWith,
  stepsOf,
  withDefaults,
} from "../../lib/setup.ts";
import { Logo } from "../Logo.tsx";
import { ThemeToggle } from "../ThemeToggle.tsx";
import type { SecretsDraft } from "./Fields.tsx";
import { LightsOn } from "./LightsOn.tsx";
import { isChosen, QuestionFields } from "./Questions.tsx";

/**
 * The signed-in part of the setup (ADR-0014, ADR-0085): one question at a time, and six at most. Each
 * answer is stored before the next question comes, so the setup goes on where it was left.
 */
export function Wizard() {
  const { data, error } = useQuery(SetupService.method.getSetup);
  if (error) {
    return (
      <Frame>
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </Frame>
    );
  }
  if (!data?.setup) {
    return (
      <Frame>
        <Skeleton className="h-64" />
      </Frame>
    );
  }
  return <Asking initial={data.setup} />;
}

/** "ready" is for answers that came all at once, from a file: nobody was asked, so nobody said that it is all. */
type Place = Question | "ready" | "end";

function Asking({ initial }: { initial: Setup }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const [setup, setSetup] = useState(initial);
  const [answers, setAnswers] = useState(() =>
    withDefaults(initial.answers ?? create(SetupAnswersSchema), initial),
  );
  const [at, setAt] = useState<Place>(() =>
    initial.finishedAt ? "end" : (nextOpen(initial, answers) ?? "ready"),
  );
  const [secrets, setSecrets] = useState<SecretsDraft>({});
  const [busy, setBusy] = useState<"" | "save" | "later">("");
  const [error, setError] = useState<string>();

  const asked = questionsOf(answers);
  const question = asked.find((q) => q.id === at);
  const number = question ? asked.indexOf(question) : -1;
  const last = number === asked.length - 1;

  function update(change: (a: SetupAnswers) => void) {
    setAnswers((prev) => {
      const next = clone(SetupAnswersSchema, prev);
      change(next);
      return next;
    });
  }

  // The focus goes to the question, so that a keyboard and a screen reader begin with it.
  function go(to: Place, problem?: string) {
    setError(problem);
    setAt(to);
    requestAnimationFrame(() => {
      document.getElementById("question")?.focus();
      window.scrollTo?.({ top: 0 });
    });
  }

  async function save(q: Question, later: boolean) {
    setBusy(later ? "later" : "save");
    setError(undefined);
    const next = clone(SetupAnswersSchema, answers);
    if (later) leaveOpen(next, q);
    // Whoever wants a language model finds it in the settings: nobody is asked for it here.
    const done = last ? [...stepsOf(q, next), SetupStep.AI] : stepsOf(q, next);
    next.done = [...new Set([...next.done, ...done])];
    try {
      const res = await createClient(SetupService, transport).saveSetup({
        answers: next,
        secrets: later ? {} : secrets,
        step: done[0],
      });
      const now = res.setup ?? setup;
      const stored = withDefaults(now.answers ?? next, now);
      setSetup(now);
      setAnswers(stored);
      setSecrets({});
      if (last) await finish(now, stored);
      else go(questionsOf(stored)[number + 1]?.id ?? "ready");
      void queryClient.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }

  async function finish(now: Setup, stored: SetupAnswers) {
    const missing = now.issues[0];
    if (missing) {
      go(questionWith(missing.step, stored), missing.message);
      return;
    }
    const open = nextOpen(now, stored);
    if (open) {
      go(open);
      return;
    }
    const res = await createClient(SetupService, transport).finishSetup({});
    if (res.setup) setSetup(res.setup);
    go("end");
  }

  async function finishNow() {
    setBusy("save");
    setError(undefined);
    try {
      await finish(setup, answers);
      void queryClient.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }

  const list = (
    <ol className="flex flex-col gap-1">
      {asked.map((q) => (
        <Line
          key={q.id}
          name={q.name}
          answer={isAnswered(setup, q.id) ? answerTo(q.id, setup.answers ?? answers) : ""}
          now={q.id === at}
          onOpen={setup.finishedAt ? undefined : () => go(q.id)}
        />
      ))}
    </ol>
  );

  if (at === "end") {
    return (
      <Frame list={list} done>
        <LightsOn setup={setup} />
      </Frame>
    );
  }
  if (!question) {
    return (
      <Frame list={list}>
        <Title
          says="Nothing is stored that you cannot change now. Choose a question to answer it again. What this server is
          for, and what it does, stays from then on."
        >
          All of it is answered
        </Title>
        <div className="rounded-2xl border border-line bg-surface p-3 lg:hidden">{list}</div>
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex justify-end">
          <Button
            size="lg"
            variant="primary"
            className="max-sm:w-full"
            busy={busy !== ""}
            onClick={() => void finishNow()}
          >
            Turn on the lights
          </Button>
        </div>
      </Frame>
    );
  }

  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    void save(question.id, false);
  };
  const before = asked[number - 1];
  const tries = question.id === "backups" && hasPlace(answers);
  const on = last ? "Finish" : "Go on";

  return (
    <Frame list={list}>
      <form onSubmit={onSubmit} aria-labelledby="question" className="flex flex-col gap-7">
        <Title over={`Question ${number + 1} of ${asked.length}`} says={question.why}>
          {question.ask}
        </Title>
        <QuestionFields
          question={question.id}
          answers={answers}
          update={update}
          setup={setup}
          secrets={secrets}
          setSecrets={setSecrets}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap items-center gap-3 max-sm:flex-col-reverse max-sm:items-stretch">
          {before && (
            <Button
              size="lg"
              variant="ghost"
              className="lg:hidden"
              disabled={busy !== ""}
              onClick={() => go(before.id)}
            >
              Back
            </Button>
          )}
          {canWait(question.id, setup.answers) && (
            <Button
              size="lg"
              variant="ghost"
              busy={busy === "later"}
              disabled={busy === "save"}
              onClick={() => void save(question.id, true)}
            >
              Ask me later
            </Button>
          )}
          <Button
            type="submit"
            size="lg"
            variant="primary"
            className="sm:ms-auto"
            busy={busy === "save"}
            disabled={busy === "later" || !isChosen(question.id, answers)}
          >
            {tries ? `Try it, and ${on.toLowerCase()}` : on}
          </Button>
        </div>
      </form>
    </Frame>
  );
}

/** The first question that is not answered, or in which something is missing. */
function nextOpen(setup: Setup, answers: SetupAnswers): Question | undefined {
  return questionsOf(answers).find((q) => !isAnswered(setup, q.id))?.id;
}

/** The setup has the page to itself: the questions at the side, and one of them in the middle. */
function Frame({
  list,
  done = false,
  children,
}: {
  list?: ReactNode;
  done?: boolean;
  children: ReactNode;
}) {
  return (
    <div className="flex min-h-dvh flex-col lg:flex-row">
      <aside className="flex flex-col gap-7 bg-side px-5 py-5 lg:sticky lg:top-0 lg:h-dvh lg:w-76 lg:shrink-0 lg:overflow-y-auto lg:px-6 lg:py-8">
        <div className="flex items-center justify-between gap-3">
          <Logo />
          <ThemeToggle />
        </div>
        {list && (
          <nav aria-label="The questions" className="max-lg:hidden">
            {list}
          </nav>
        )}
        {!done && (
          <p className="mt-auto text-sm text-fg-muted max-lg:hidden">
            All of it is kept as you go. You can stop, and come back.{" "}
            <Link to="/console/account" className="underline underline-offset-4">
              Your account
            </Link>
          </p>
        )}
      </aside>
      <main className="flex min-w-0 flex-1 flex-col items-center px-4 py-8 sm:px-10 lg:py-20">
        <div className="flex w-full max-w-190 flex-col gap-7">{children}</div>
      </main>
    </div>
  );
}

/** What is asked, large. */
function Title({ over, says, children }: { over?: string; says?: ReactNode; children: ReactNode }) {
  return (
    <div>
      {over && <p className="mb-1 text-sm text-fg-muted lg:hidden">{over}</p>}
      <h1
        id="question"
        tabIndex={-1}
        className="text-3xl font-semibold tracking-tight outline-none sm:text-4xl"
      >
        {children}
      </h1>
      {says && <p className="mt-2.5 text-fg-muted sm:text-lg">{says}</p>}
    </div>
  );
}

/** One question in the list, and what was answered. */
function Line({
  name,
  answer,
  now,
  onOpen,
}: {
  name: string;
  answer: string;
  now: boolean;
  onOpen?: () => void;
}) {
  const later = answer === "Later";
  const done = answer !== "" && !later;
  const inside = (
    <>
      <span
        aria-hidden
        className={`mt-0.5 grid size-5.5 shrink-0 place-items-center rounded-full ${
          done && !now
            ? "bg-success-fg text-surface"
            : `border-2 ${now ? "border-primary-fg" : "border-line-strong"}`
        }`}
      >
        {done && !now && <Check size={13} strokeWidth={3} />}
      </span>
      <span className="min-w-0">
        <span className={`block ${now ? "font-semibold text-fg" : "font-medium"}`}>{name}</span>{" "}
        {(now || answer) && (
          <span className="block text-sm break-words text-fg-muted">{now ? "Now" : answer}</span>
        )}
      </span>
    </>
  );
  const look = `flex w-full gap-3 rounded-lg px-3 py-2 text-start ${
    now ? "bg-surface" : answer ? "text-fg" : "text-fg-muted"
  }`;
  return (
    <li>
      {onOpen ? (
        <button
          type="button"
          onClick={onOpen}
          aria-current={now ? "step" : undefined}
          className={`${look} hover:bg-surface focus-visible:outline-2 focus-visible:outline-focus`}
        >
          {inside}
        </button>
      ) : (
        <span className={look}>{inside}</span>
      )}
    </li>
  );
}
