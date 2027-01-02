// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { Client } from "@connectrpc/connect";
import type { HelpPageService, PageInList, ReadHelpPageResponse } from "@innkeeper/api";
import { Badge, Button, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useEffect, useState } from "react";
import { Answer } from "../components/ai/Answer.tsx";
import { errorMessage } from "../lib/errors.ts";
import { at } from "../lib/frontWords.ts";
import { helpWords } from "./helpWords.ts";
import { isNotFound, NotHere } from "./ShopApp.tsx";
import { useTitle } from "./title.ts";
import { type Language, shopWords } from "./words.ts";

export type HelpClient = Pick<
  Client<typeof HelpPageService>,
  "listHelpPages" | "readHelpPage" | "sayWhetherItHelped"
>;

/** All help pages of the host's, or those for some words (ADR-0055). */
export function HelpPages({
  client,
  language,
  host,
}: {
  client: HelpClient;
  language: Language;
  host?: string;
}) {
  const w = helpWords[language];
  const [words, setWords] = useState("");
  const [sought, setSought] = useState("");
  // What is there, with the words for which it was sought: the answer may come later than new words.
  const [found, setFound] = useState<{ words: string; pages: PageInList[] }>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    let over = false;
    setError(undefined);
    client.listHelpPages({ language, text: sought }).then(
      (r) => !over && setFound({ words: sought, pages: r.pages }),
      (e) => !over && setError(e),
    );
    return () => {
      over = true;
    };
  }, [client, language, sought]);
  useTitle(w.title, host);
  const pages = found?.pages;
  const by = found?.words ?? "";
  const subjects = [...new Set(pages?.map((p) => p.subject))];
  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-3xl font-semibold tracking-tight">{w.title}</h1>
      <search>
        <form
          aria-label={w.title}
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            setSought(words.trim());
          }}
          className="grid max-w-2xl items-end gap-3 sm:grid-cols-[1fr_auto]"
        >
          <Field
            label={w.find}
            type="search"
            autoComplete="off"
            maxLength={200}
            value={words}
            onChange={(e) => {
              setWords(e.target.value);
              if (e.target.value === "") setSought("");
            }}
          />
          <Button type="submit" variant="primary">
            {w.look}
          </Button>
        </form>
      </search>
      {error !== undefined && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!pages && !error && <p className="text-fg-muted">{shopWords[language].loading}</p>}
      <div aria-live="polite" className="text-fg-muted">
        {pages && by !== "" && (pages.length > 0 ? w.found(pages.length, by) : w.nothing(by))}
        {pages?.length === 0 && by === "" && w.none}
      </div>
      {by !== "" ? (
        <List pages={pages ?? []} label={w.title} language={language} />
      ) : (
        subjects.map((s) => (
          <section key={s} className="flex flex-col gap-3">
            <h2 className="text-lg font-semibold">{w.subjects[s]}</h2>
            <List
              pages={pages?.filter((p) => p.subject === s) ?? []}
              label={w.subjects[s]}
              language={language}
            />
          </section>
        ))
      )}
    </div>
  );
}

function List({
  pages,
  label,
  language,
}: {
  pages: PageInList[];
  label: string;
  language: Language;
}) {
  if (pages.length === 0) return null;
  return (
    <ul aria-label={label} className="grid gap-3 sm:grid-cols-2">
      {pages.map((p) => (
        <li
          key={p.slug}
          lang={p.language}
          className="flex min-w-0 flex-col gap-1 rounded-lg border border-line bg-surface p-4"
        >
          <span className="flex flex-wrap items-center gap-2">
            <a
              href={at(`/store/help/${p.slug}`, language)}
              className="font-medium break-words underline underline-offset-4"
            >
              {p.title}
            </a>
            {p.customersOnly && (
              <span lang={language}>
                <Badge tone="neutral">{helpWords[language].customers}</Badge>
              </span>
            )}
          </span>
          <span className="text-sm break-words text-fg-muted">{p.begins}</span>
        </li>
      ))}
    </ul>
  );
}

/** One help page, and whether it helped. */
export function HelpPage({
  client,
  slug,
  language,
  host,
}: {
  client: HelpClient;
  slug: string;
  language: Language;
  /** Whose page it is, for the title. */
  host?: string;
}) {
  const w = helpWords[language];
  const [read, setRead] = useState<ReadHelpPageResponse>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    let over = false;
    client.readHelpPage({ slug, language }).then(
      (r) => !over && setRead(r),
      (e) => !over && setError(e),
    );
    return () => {
      over = true;
    };
  }, [client, slug, language]);
  const page = read?.page;
  useTitle(page?.title, host);
  const all = (
    <a href={at("/store/help", language)} className="text-sm underline underline-offset-4">
      {w.all}
    </a>
  );
  if (isNotFound(error)) {
    return (
      <>
        <NotHere language={language} />
        <p>{all}</p>
      </>
    );
  }
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!read || !page) return <p className="text-fg-muted">{shopWords[language].loading}</p>;
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <p>{all}</p>
      {page.language !== language && <Notice tone="info">{w.otherLanguage}</Notice>}
      <article lang={page.language} className="flex flex-col gap-4">
        <h1 className="text-3xl font-semibold tracking-tight break-words">{page.title}</h1>
        <Answer text={read.text} rich={{ query: `?language=${language}` }} />
      </article>
      {read.changedAt && (
        <p className="text-sm text-fg-muted">
          {w.changed(
            timestampDate(read.changedAt).toLocaleDateString(language, { dateStyle: "long" }),
          )}
        </p>
      )}
      <Helped key={page.slug} client={client} page={page} language={language} />
    </div>
  );
}

function Helped({
  client,
  page,
  language,
}: {
  client: HelpClient;
  page: PageInList;
  language: Language;
}) {
  const w = helpWords[language];
  const [said, setSaid] = useState<boolean>();
  function say(helped: boolean) {
    setSaid(helped);
    // Nobody has to try it again if it is not counted.
    client.sayWhetherItHelped({ slug: page.slug, language: page.language, helped }).catch(() => {});
  }
  return (
    <section aria-label={w.helped} className="flex flex-col gap-3 border-t border-line pt-4">
      {said === undefined ? (
        <div className="flex flex-wrap items-center gap-3">
          <span>{w.helped}</span>
          <Button onClick={() => say(true)}>{w.yes}</Button>
          <Button onClick={() => say(false)}>{w.no}</Button>
        </div>
      ) : (
        <div role="status" className="flex flex-col gap-2">
          <p>{w.thanks}</p>
          {!said && (
            <p>
              {w.more}{" "}
              <a href="/panel/help" className="underline underline-offset-4">
                {w.ask}
              </a>
            </p>
          )}
        </div>
      )}
    </section>
  );
}
