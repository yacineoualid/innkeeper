// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HelpPageService, type PageInList } from "@innkeeper/api";
import { SelectField } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { ArrowUpRight, FileText } from "lucide-react";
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
    <section aria-label="This may answer it" className="mt-5 text-sm">
      <p className="pb-1.5 text-fg-muted">This may answer it</p>
      <ul className="divide-y divide-line border-y border-line">
        {pages.map((p) => (
          <li key={p.slug} lang={p.language}>
            {/* In a new tab: what somebody has written stays. */}
            <a
              href={pageHref(p)}
              target="_blank"
              rel="noreferrer"
              className="group flex items-center gap-3.5 rounded-md py-3 focus-visible:outline-2 focus-visible:outline-focus"
            >
              <FileText aria-hidden size={21} className="shrink-0 text-primary-fg" />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="font-medium [overflow-wrap:anywhere] group-hover:underline">
                  {p.title}
                </span>
                <span className="line-clamp-2 [overflow-wrap:anywhere] text-fg-muted">
                  {p.begins}
                </span>
              </span>
              <ArrowUpRight aria-hidden size={18} className="shrink-0 text-fg-muted" />
              <span className="sr-only">(opens in a new tab)</span>
            </a>
          </li>
        ))}
      </ul>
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
