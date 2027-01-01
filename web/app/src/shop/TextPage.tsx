// SPDX-License-Identifier: AGPL-3.0-only

import type { ReadShopTextResponse } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { useEffect, useState } from "react";
import { Answer } from "../components/ai/Answer.tsx";
import { errorMessage } from "../lib/errors.ts";
import { isNotFound, NotHere, type ShopClient } from "./ShopApp.tsx";
import { type Language, shopWords } from "./words.ts";

/** One of the host's texts, such as the terms. */
export function TextPage({
  client,
  versionId,
  language,
}: {
  client: ShopClient;
  versionId: string;
  language: Language;
}) {
  const [text, setText] = useState<ReadShopTextResponse>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    let over = false;
    client.readShopText({ versionId, language }).then(
      (t) => !over && setText(t),
      (e) => !over && setError(e),
    );
    return () => {
      over = true;
    };
  }, [client, versionId, language]);
  useEffect(() => {
    if (text) document.title = text.name;
  }, [text]);
  if (isNotFound(error)) return <NotHere language={language} />;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!text) return <p className="text-fg-muted">{shopWords[language].loading}</p>;
  return (
    <article lang={text.language} className="flex max-w-3xl flex-col gap-4">
      <h1 className="text-3xl leading-tight font-semibold tracking-tight break-words">
        {text.name}
      </h1>
      <Answer text={text.body} />
    </article>
  );
}
