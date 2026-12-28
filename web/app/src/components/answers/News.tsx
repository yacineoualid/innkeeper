// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type NewsInList, NewsService } from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Megaphone } from "lucide-react";
import { errorMessage } from "../../lib/errors.ts";
import { Answer } from "../ai/Answer.tsx";
import { useAction } from "../domains/useAction.ts";
import { helpLanguage } from "../support/Pages.tsx";

/** How much that is new stands on the first page. The rest follows once somebody has read that. */
const most = 2;

/** What is new from the host, on the panel's first page until somebody has read it (ADR-0055). */
export function UnreadNews() {
  const client = createClient(NewsService, useTransport());
  const { data, refetch } = useQuery(
    NewsService.method.listNews,
    { language: helpLanguage() },
    { retry: false },
  );
  const { busy, error, run } = useAction(refetch);
  const all = data?.news.filter((n) => n.unread) ?? [];
  if (all.length === 0) return null;
  return (
    <Card
      title="News"
      actions={
        <Link to="/panel/news" className="text-sm underline underline-offset-4">
          All news
        </Link>
      }
    >
      <ul aria-label="What is new" className="flex flex-col divide-y divide-line">
        {all.slice(0, most).map((n) => (
          <li key={n.id} className="flex flex-col items-start gap-3 py-4 first:pt-0 last:pb-0">
            <Text news={n} first />
            <Button
              size="sm"
              busy={busy === n.id}
              aria-label={`I have read it: ${n.title}`}
              onClick={() => void run(n.id, () => client.markNewsRead({ id: n.id }))}
            >
              I have read it
            </Button>
          </li>
        ))}
      </ul>
      {all.length > most && (
        <p className="mt-4 text-sm text-fg-muted">And {all.length - most} more.</p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </Card>
  );
}

/** All news that is shown now to whoever is signed in. */
export function AllNews() {
  const { data, error } = useQuery(NewsService.method.listNews, { language: helpLanguage() });
  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-2xl font-semibold">News</h1>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!data && !error && <p className="text-fg-muted">Loading…</p>}
      {data?.news.length === 0 && (
        <EmptyState icon={<Megaphone size={28} />} title="There is no news">
          What your host has to tell stands here.
        </EmptyState>
      )}
      {data && data.news.length > 0 && (
        <ul aria-label="News" className="flex flex-col gap-4">
          {data.news.map((n) => (
            <li
              key={n.id}
              className="flex flex-col gap-3 rounded-lg border border-line bg-surface p-5"
            >
              <Text news={n} />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Text({ news: n, first = false }: { news: NewsInList; first?: boolean }) {
  const Heading = first ? "h3" : "h2";
  return (
    <article lang={n.language} className="flex w-full min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <Heading className="font-semibold break-words">{n.title}</Heading>
        {n.unread && !first && (
          <span lang="en">
            <Badge tone="accent">New</Badge>
          </span>
        )}
      </div>
      {n.shownFrom && (
        <p lang="en" className="text-sm text-fg-muted">
          {timestampDate(n.shownFrom).toLocaleDateString(undefined, { dateStyle: "long" })}
        </p>
      )}
      <Answer text={n.text} rich={{ query: `?language=${n.language}` }} />
    </article>
  );
}
