// SPDX-License-Identifier: AGPL-3.0-only

import { type Client, Code, ConnectError } from "@connectrpc/connect";
import { type ReadShopfrontResponse, type ShopService, TermsRole } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { type ReactNode, useCallback, useEffect, useState } from "react";
import { HostName } from "../components/Logo.tsx";
import { RunsOn } from "../components/RunsOn.tsx";
import { ThemeToggle } from "../components/ThemeToggle.tsx";
import { errorMessage } from "../lib/errors.ts";
import { bestLanguage, ownName } from "../lib/languages.ts";
import { DomainsPage } from "./DomainsPage.tsx";
import { DonePage } from "./DonePage.tsx";
import { FrontPage } from "./FrontPage.tsx";
import { type HelpClient, HelpPage, HelpPages } from "./HelpPages.tsx";
import { helpWords } from "./helpWords.ts";
import { type NewsClient, NewsPage, newsWords } from "./NewsPage.tsx";
import { OrderPage } from "./OrderPage.tsx";
import { at, domainOf } from "./parts.tsx";
import { TextPage } from "./TextPage.tsx";
import { type Language, shopWords } from "./words.ts";

export type ShopClient = Client<typeof ShopService>;

const languages = ["de", "en"] as const;
const isLanguage = (s: string | null): s is Language => s === "de" || s === "en";

/** The shop (ADR-0051): what is on sale, an order, how it goes on, and the host's texts. */
export function ShopApp({
  path,
  search,
  client,
  help,
  news,
}: {
  path: string;
  search: string;
  client: ShopClient;
  help: HelpClient;
  news: NewsClient;
}) {
  const asked = new URLSearchParams(search);
  const [language, setLanguage] = useState<Language>(() => {
    const wanted = asked.get("language");
    return isLanguage(wanted) ? wanted : (bestLanguage(["en", "de"]) as Language);
  });
  const [front, setFront] = useState<ReadShopfrontResponse>();
  const [error, setError] = useState<unknown>();
  const w = shopWords[language];
  const [, , part = "", id = ""] = path.split("/");

  const read = useCallback(async () => {
    setError(undefined);
    try {
      setFront(await client.readShopfront({ language }));
    } catch (e) {
      setError(e);
    }
  }, [client, language]);
  useEffect(() => void read(), [read]);
  useEffect(() => {
    document.documentElement.lang = language;
  }, [language]);

  function choose(l: Language) {
    setLanguage(l);
    const now = new URLSearchParams(location.search);
    now.set("language", l);
    history.replaceState(null, "", `${location.pathname}?${now}`);
  }

  let page: ReactNode;
  if (part === "done") {
    // An order can be looked at whether the shop is open or not.
    page = (
      <DonePage
        client={client}
        token={id}
        language={language}
        back={asked.has("redirect_status")}
      />
    );
  } else if (part === "news") {
    page = <NewsPage client={news} language={language} />;
  } else if (part === "help") {
    // Whoever looks for help finds it, whether there is a shop or not.
    page = id ? (
      <HelpPage client={help} slug={id} language={language} />
    ) : (
      <HelpPages client={help} language={language} />
    );
  } else if (error) {
    page = (
      <Notice tone="danger" title={w.wrong}>
        <div className="flex flex-col items-start gap-3">
          <p>{errorMessage(error)}</p>
          <Button onClick={() => void read()}>{w.tryAgain}</Button>
        </div>
      </Notice>
    );
  } else if (!front) {
    page = <p className="text-fg-muted">{w.loading}</p>;
  } else if (!front.open) {
    page = (
      <div className="flex flex-col gap-2">
        <h1 className="text-3xl font-semibold tracking-tight">{front.none ? w.none : w.closed}</h1>
        <p className="text-fg-muted">{front.none ? w.noneText : w.closedText}</p>
      </div>
    );
  } else if (part === "") {
    page = <FrontPage front={front} language={language} />;
  } else if (part === "order") {
    page = (
      <OrderPage
        client={client}
        front={front}
        productId={id}
        period={asked.get("period") ?? ""}
        voucher={asked.get("voucher") ?? ""}
        domain={domainOf(location.hash)}
        language={language}
      />
    );
  } else if (part === "domains") {
    page = <DomainsPage client={client} front={front} language={language} />;
  } else if (part === "text") {
    page = <TextPage client={client} versionId={id} language={language} />;
  } else {
    page = <NotHere language={language} />;
  }

  return (
    <div className="flex min-h-dvh flex-col">
      <header className="border-b border-line bg-surface">
        <div className="mx-auto flex w-full max-w-5xl flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
          <a href={at("/store", language)} className="min-w-0 text-lg font-semibold break-words">
            {/* A host who sells nothing may not have said who they are. */}
            <HostName>{front ? front.host || location.host : "…"}</HostName>
          </a>
          <div className="flex items-center gap-4 text-sm">
            {languages.map((l) => (
              <button
                key={l}
                type="button"
                lang={l}
                aria-pressed={l === language}
                onClick={() => choose(l)}
                className={
                  l === language ? "font-medium" : "text-fg-muted underline underline-offset-4"
                }
              >
                {ownName(l)}
              </button>
            ))}
            {front?.news && (
              <a href={at("/store/news", language)} className="underline underline-offset-4">
                {newsWords[language].title}
              </a>
            )}
            {front?.statusUrl && (
              <a href={front.statusUrl} className="underline underline-offset-4">
                {w.status}
              </a>
            )}
            {front?.helpPages && (
              <a href={at("/store/help", language)} className="underline underline-offset-4">
                {helpWords[language].title}
              </a>
            )}
            <a href="/sign-in" className="underline underline-offset-4">
              {w.signIn}
            </a>
            <ThemeToggle />
          </div>
        </div>
      </header>
      <main className="mx-auto flex w-full max-w-5xl flex-1 flex-col gap-6 px-4 py-8">
        {front?.staffOnly && <Notice tone="warning">{w.staffOnly}</Notice>}
        {page}
      </main>
      <Foot front={front} language={language} />
    </div>
  );
}

export function NotHere({ language, text }: { language: Language; text?: string }) {
  const w = shopWords[language];
  return (
    <div className="flex flex-col gap-3">
      <h1 className="text-2xl font-semibold tracking-tight">{w.notFound}</h1>
      {text && <p>{text}</p>}
      <p>
        <a href={at("/store", language)} className="underline underline-offset-4">
          {w.back}
        </a>
      </p>
    </div>
  );
}

/** Whether an error says that something is not there. */
export const isNotFound = (e: unknown) => e instanceof ConnectError && e.code === Code.NotFound;

// The order in which people look for them.
const order = [
  TermsRole.PROVIDER,
  TermsRole.PRIVACY,
  TermsRole.TERMS,
  TermsRole.WITHDRAWAL,
  TermsRole.ACCESSIBILITY,
  TermsRole.DATA,
  TermsRole.OTHER,
];

/** The host's texts, and how to end a contract or withdraw: the law wants them on every page. */
function Foot({ front, language }: { front?: ReadShopfrontResponse; language: Language }) {
  const w = shopWords[language];
  const texts = [...(front?.texts ?? [])].sort(
    (a, b) => order.indexOf(a.role) - order.indexOf(b.role),
  );
  return (
    <footer className="border-t border-line bg-surface">
      <nav
        aria-label={front?.host || "Shop"}
        className="mx-auto flex w-full max-w-5xl flex-wrap items-center gap-x-6 gap-y-3 px-4 py-6 text-sm"
      >
        {texts.map((t) => (
          <a
            key={t.versionId}
            href={at(`/store/text/${t.versionId}`, language)}
            className="underline underline-offset-4"
          >
            {t.name}
          </a>
        ))}
        {!front?.none && (
          <a
            href={at("/cancel", language)}
            className="rounded-md border border-line-strong px-3 py-1.5 font-medium"
          >
            {w.cancel}
          </a>
        )}
        {front?.withdraw && (
          <a
            href={at("/withdraw", language)}
            className="rounded-md border border-line-strong px-3 py-1.5 font-medium"
          >
            {w.withdraw}
          </a>
        )}
        <a href={at("/report", language)} className="underline underline-offset-4">
          {w.report}
        </a>
        {front?.helpEmail && (
          <span>
            {w.questions}{" "}
            <a href={`mailto:${front.helpEmail}`} className="underline underline-offset-4">
              {front.helpEmail}
            </a>
          </span>
        )}
        <RunsOn before={w.runsOn} />
      </nav>
    </footer>
  );
}
