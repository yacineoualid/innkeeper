// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { Client } from "@connectrpc/connect";
import type { NewsInList, NewsService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { useEffect, useState } from "react";
import { Answer } from "../components/ai/Answer.tsx";
import { errorMessage } from "../lib/errors.ts";
import { useTitle } from "./title.ts";
import { type Language, shopWords } from "./words.ts";

export type NewsClient = Pick<Client<typeof NewsService>, "listNews">;

export const newsWords: Record<Language, { title: string; none: string; feed: string }> = {
  en: { title: "News", none: "There is no news now.", feed: "As a feed (Atom)" },
  de: { title: "Neuigkeiten", none: "Es gibt nichts Neues.", feed: "Als Feed (Atom)" },
};

/** The host's news for everybody (ADR-0055, decision 9). */
export function NewsPage({
  client,
  language,
  host,
}: {
  client: NewsClient;
  language: Language;
  host?: string;
}) {
  const w = newsWords[language];
  const [news, setNews] = useState<NewsInList[]>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    let over = false;
    client.listNews({ language }).then(
      (r) => !over && setNews(r.news),
      (e) => !over && setError(e),
    );
    return () => {
      over = true;
    };
  }, [client, language]);
  const feed = `/store/news.xml?language=${language}`;
  useTitle(w.title, host);
  // Programs that read feeds find it by this.
  useEffect(() => {
    const link = document.createElement("link");
    Object.assign(link, { rel: "alternate", type: "application/atom+xml", href: feed });
    document.head.append(link);
    return () => link.remove();
  }, [feed]);
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <h1 className="text-3xl font-semibold tracking-tight">{w.title}</h1>
      {error !== undefined && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!news && error === undefined && (
        <p className="text-fg-muted">{shopWords[language].loading}</p>
      )}
      {news?.length === 0 && <p className="text-fg-muted">{w.none}</p>}
      {news?.map((n) => (
        <article
          key={n.id}
          lang={n.language}
          className="flex min-w-0 flex-col gap-2 rounded-lg border border-line bg-surface p-5"
        >
          <h2 className="text-lg font-semibold break-words">{n.title}</h2>
          {n.shownFrom && (
            <p lang={language} className="text-sm text-fg-muted">
              {timestampDate(n.shownFrom).toLocaleDateString(language, { dateStyle: "long" })}
            </p>
          )}
          <Answer text={n.text} rich={{ query: `?language=${language}` }} />
        </article>
      ))}
      <p>
        <a href={feed} className="text-sm underline underline-offset-4">
          {w.feed}
        </a>
      </p>
    </div>
  );
}
