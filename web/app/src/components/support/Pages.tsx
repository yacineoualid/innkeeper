// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HelpPageService, type PageInList } from "@innkeeper/api";
import { SelectField } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { pageLanguages } from "../../lib/answers.ts";
import { useDebounced } from "../../lib/debounce.ts";
import { bestLanguage } from "../../lib/languages.ts";

/** Where a help page is for whoever is signed in here. */
export const pageHref = (p: PageInList) => `/store/help/${p.slug}?language=${p.language}`;

/** The language in which somebody reads help pages. */
export const helpLanguage = () => bestLanguage(Object.keys(pageLanguages));

/** How many pages stand under what somebody writes. */
const most = 3;

/**
 * The help pages that fit what somebody writes in a few words (ADR-0055, decision 5). They open beside
 * it, and nothing stands in the way of asking all the same.
 */
export function Fitting({ text }: { text: string }) {
  const words = useDebounced(text.trim(), 400);
  return (
    <div aria-live="polite">
      {text.trim() !== "" && words.length > 2 && <Found words={words} />}
    </div>
  );
}

/** The best of what fits some words. While somebody goes on, what was there before stays. */
function Found({ words }: { words: string }) {
  const { data } = useQuery(
    HelpPageService.method.listHelpPages,
    { language: helpLanguage(), text: words },
    { placeholderData: keepPreviousData, retry: false },
  );
  const pages = data?.pages.slice(0, most) ?? [];
  if (pages.length === 0) return null;
  return (
    <section
      aria-label="Perhaps this helps"
      className="flex flex-col gap-2 rounded-lg border border-line bg-canvas p-4 text-sm"
    >
      <p className="font-medium">Perhaps this helps</p>
      <ul className="flex flex-col gap-2">
        {pages.map((p) => (
          <li key={p.slug} lang={p.language} className="flex min-w-0 flex-col">
            <a
              href={pageHref(p)}
              target="_blank"
              rel="noreferrer"
              className="self-start break-words underline underline-offset-4"
            >
              {p.title}
            </a>
            <span className="line-clamp-2 break-words text-fg-muted">{p.begins}</span>
          </li>
        ))}
      </ul>
      <p className="text-fg-muted">They open in a new tab. What you write here stays.</p>
    </section>
  );
}

/** Puts a link to one of the help pages into what the staff write. */
export function PutPage({ text, onText }: { text: string; onText: (text: string) => void }) {
  const list = HelpPageService.method.listHelpPages;
  const en = useQuery(list, { language: "en" }, { retry: false }).data;
  const de = useQuery(list, { language: "de" }, { retry: false }).data;
  // A page that is there in one language only is in both lists.
  const pages = [
    ...(en?.pages ?? []),
    ...(de?.pages.filter((p) => p.language === "de" && !en?.pages.some((e) => same(e, p))) ?? []),
  ];
  const address = en?.address || window.location.origin;
  if (pages.length === 0) return null;
  return (
    <SelectField
      label="Put in a link to a help page"
      className="sm:max-w-80"
      value=""
      onChange={(e) => {
        const p = pages[Number(e.target.value)];
        if (!p) return;
        const link = `${p.title}: ${address}${pageHref(p)}`;
        onText(text.trim() ? `${text.trimEnd()}\n\n${link}` : link);
      }}
    >
      <option value="">Choose…</option>
      {pages.map((p, i) => (
        <option key={`${p.slug} ${p.language}`} value={i}>
          {p.title} (
          {[pageLanguages[p.language], p.customersOnly && "for customers"]
            .filter(Boolean)
            .join(", ")}
          )
        </option>
      ))}
    </SelectField>
  );
}

const same = (a: PageInList, b: PageInList) => a.slug === b.slug && a.language === b.language;
