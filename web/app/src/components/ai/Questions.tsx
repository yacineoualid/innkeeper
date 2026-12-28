// SPDX-License-Identifier: AGPL-3.0-only

import { useInfiniteQuery, useQuery } from "@connectrpc/connect-query";
import {
  AiService,
  type Exchanged,
  Exchanged_Kind,
  type Question,
  QuestionState,
} from "@innkeeper/api";
import { Button, Card, Dialog, Notice, SkeletonText } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { dollars, providerName, questionKind, questionState } from "../../lib/ai.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { Scrolling } from "./Scrolling.tsx";

/** All that a language model was asked in 90 days (ADR-0042, decision 8); nothing if that is nothing. */
export function QuestionsCard() {
  const { data, error, fetchNextPage, hasNextPage, isFetchingNextPage } = useInfiniteQuery(
    AiService.method.listQuestions,
    { beforeId: "" },
    {
      pageParamKey: "beforeId",
      getNextPageParam: (last) => (last.more ? last.questions.at(-1)?.id : undefined),
    },
  );
  const questions = data?.pages.flatMap((p) => p.questions) ?? [];
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (questions.length === 0) return null;
  return (
    <Card title="What the AI was asked">
      <ul aria-label="What the AI was asked" className="flex flex-col divide-y divide-line">
        {questions.map((q) => (
          <Row key={q.id} question={q} />
        ))}
      </ul>
      {hasNextPage && (
        <div className="mt-4">
          <Button busy={isFetchingNextPage} onClick={() => void fetchNextPage()}>
            Load older questions
          </Button>
        </div>
      )}
    </Card>
  );
}

function Row({ question: q }: { question: Question }) {
  return (
    <li className="flex flex-wrap items-start justify-between gap-3 py-3">
      <div className="min-w-0 flex-1 text-sm">
        <p className="break-words">
          {q.forgotten ? "About a ticket that was deleted, and with it all that was sent" : q.about}
        </p>
        <p className="text-fg-muted">
          {questionKind(q.kind)} by {q.byItself ? "itself" : q.by || "somebody who is gone"},{" "}
          {q.at ? formatTime(q.at) : ""}: {questionState(q.state)}
          {q.cost > 0n && `, ${dollars(q.cost)}`}
        </p>
        {q.state === QuestionState.FAILED && q.problem && (
          <p className="text-fg-muted">{q.problem}</p>
        )}
        {q.ticketId && (
          <Link
            to="/console/support/$ticketId"
            params={{ ticketId: q.ticketId }}
            className="underline underline-offset-4"
          >
            Ticket {q.ticketNumber}
          </Link>
        )}
      </div>
      {!q.forgotten && <Whole question={q} />}
    </li>
  );
}

function Whole({ question: q }: { question: Question }) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog
      title="What went out, and what came back"
      description={`${providerName(q.provider)}, ${q.model}: ${q.tokensRead} tokens read and ${q.tokensWritten} written, in ${q.rounds} ${q.rounds === 1 ? "round" : "rounds"}.`}
      open={open}
      onOpenChange={setOpen}
      trigger={
        <Button size="sm" aria-label={`Read all of: ${q.about}`}>
          Read all of it
        </Button>
      }
    >
      {open && <Exchange id={q.id} />}
    </Dialog>
  );
}

function Exchange({ id }: { id: string }) {
  const { data, error } = useQuery(AiService.method.readQuestion, { id });
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <SkeletonText lines={4} />;
  return (
    <ol className="flex flex-col gap-3">
      {data.exchange.map((e, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the list does not change
        <li key={i}>
          <p className="font-medium">{labelOf(e)}</p>
          <Scrolling label={labelOf(e)} className="mt-1 max-h-48">
            {e.text}
          </Scrolling>
        </li>
      ))}
    </ol>
  );
}

function labelOf(e: Exchanged): string {
  switch (e.kind) {
    case Exchanged_Kind.BEGINNING:
      return "What Innkeeper tells it first";
    case Exchanged_Kind.QUESTION:
      return "The question";
    case Exchanged_Kind.LOOK:
      return `It wants to look: ${e.title}`;
    case Exchanged_Kind.SEEN:
      return e.title ? `What it saw: ${e.title}` : "What it saw";
    default:
      return "It answered";
  }
}
