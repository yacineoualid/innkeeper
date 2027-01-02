// SPDX-License-Identifier: AGPL-3.0-only

import { type Client, Code, ConnectError } from "@connectrpc/connect";
import type { ReadShopfrontResponse, ShopService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { type ReactNode, useCallback, useEffect, useState } from "react";
import { Front } from "../components/front/Front.tsx";
import { errorMessage } from "../lib/errors.ts";
import { at, isFrontLanguage } from "../lib/frontWords.ts";
import { bestLanguage } from "../lib/languages.ts";
import { DomainsPage } from "./DomainsPage.tsx";
import { DonePage } from "./DonePage.tsx";
import { FrontPage } from "./FrontPage.tsx";
import { type HelpClient, HelpPage, HelpPages } from "./HelpPages.tsx";
import { type NewsClient, NewsPage } from "./NewsPage.tsx";
import { OrderPage } from "./OrderPage.tsx";
import { domainOf, nameOf } from "./parts.tsx";
import { TextPage } from "./TextPage.tsx";
import { type Language, shopWords } from "./words.ts";

export type ShopClient = Client<typeof ShopService>;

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
    return isFrontLanguage(wanted) ? wanted : (bestLanguage(["en", "de"]) as Language);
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
    page = <NewsPage client={news} language={language} host={front?.host} />;
  } else if (part === "help") {
    // Whoever looks for help finds it, whether there is a shop or not.
    page = id ? (
      <HelpPage client={help} slug={id} language={language} host={front?.host} />
    ) : (
      <HelpPages client={help} language={language} host={front?.host} />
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
    page = (
      <DomainsPage
        client={client}
        front={front}
        wanted={nameOf(location.hash)}
        language={language}
      />
    );
  } else if (part === "text") {
    page = <TextPage client={client} versionId={id} language={language} host={front.host} />;
  } else {
    page = <NotHere language={language} />;
  }

  return (
    <Front
      // A host who sells nothing may not have said who they are.
      foot={front?.foot && { ...front.foot, host: front.host || location.host }}
      language={language}
      onLanguage={choose}
      ways
      signIn={part !== "done"}
    >
      {front?.staffOnly && <Notice tone="warning">{w.staffOnly}</Notice>}
      {page}
    </Front>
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
