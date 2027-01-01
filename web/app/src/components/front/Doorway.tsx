// SPDX-License-Identifier: AGPL-3.0-only

import { type ReactNode, useEffect } from "react";
import type { FrontLanguage } from "../../lib/frontWords.ts";
import { wayInWords } from "../../lib/wayInWords.ts";
import { BigMark } from "../Logo.tsx";

/**
 * One column in the middle of the page (ADR-0086): a door, what is behind it, and the one thing to do. A
 * form of the law's has no door, and more room.
 */
export function Doorway({
  title,
  intro,
  wide = false,
  children,
}: {
  title: string;
  intro?: ReactNode;
  wide?: boolean;
  children?: ReactNode;
}) {
  return (
    <div
      className={`mx-auto flex w-full flex-col gap-6 py-2 ${wide ? "max-w-140" : "max-w-115 sm:py-4"}`}
    >
      <div className="flex flex-col items-center gap-2 text-center">
        {!wide && (
          <span aria-hidden className="mb-3">
            <BigMark />
          </span>
        )}
        <h1 className="text-3xl leading-tight font-semibold tracking-tight break-words sm:text-4xl sm:tracking-tighter">
          {title}
        </h1>
        {intro && <div className="text-fg-muted [overflow-wrap:anywhere] sm:text-lg">{intro}</div>}
      </div>
      {children}
    </div>
  );
}

/** Says what a passkey is to whoever asks. */
export function WhatIsAPasskey({ language }: { language: FrontLanguage }) {
  const w = wayInWords[language];
  return (
    <details className="border-t border-line pt-4 text-sm">
      <summary className="cursor-pointer font-medium pointer-coarse:min-h-11">{w.what}</summary>
      <p className="mt-2 text-fg-muted">{w.whatText}</p>
    </details>
  );
}

/** Has the document be in a language as long as a page is. */
export function useDocumentLanguage(language: FrontLanguage) {
  useEffect(() => {
    const before = document.documentElement.lang;
    document.documentElement.lang = language;
    return () => {
      document.documentElement.lang = before;
    };
  }, [language]);
}

/** What a page of a form has around its fields. */
export const formCard =
  "flex flex-col gap-5 rounded-2xl border border-line bg-surface p-5 sm:p-6.5";
