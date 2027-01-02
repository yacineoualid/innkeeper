// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { ShopService } from "@innkeeper/api";
import type { ReactNode } from "react";
import { useFace } from "../lib/brand.ts";
import type { FrontLanguage } from "../lib/frontWords.ts";
import { Doorway, useDocumentLanguage } from "./front/Doorway.tsx";
import { Front } from "./front/Front.tsx";

/** What the pages before the panel have around them, and who the host is. */
export function useFoot(language: FrontLanguage) {
  const foot = useQuery(
    ShopService.method.readFoot,
    { language },
    { staleTime: Number.POSITIVE_INFINITY },
  ).data?.foot;
  const face = useFace();
  return { foot, host: face?.name || foot?.host || "" };
}

/** Frame for the pages before the panel: signing in, an invitation, ending a contract, the first setup. */
export function AuthLayout({
  title,
  intro,
  language = "en",
  onLanguage,
  signIn = false,
  wide = false,
  children,
}: {
  /** Without one, what is in it has its own: it changes on the way. */
  title?: string;
  intro?: ReactNode;
  language?: FrontLanguage;
  /** Without it, the page is in this language alone. */
  onLanguage?: (language: FrontLanguage) => void;
  /** With the way to sign in at the top. */
  signIn?: boolean;
  /** For a form that the law wants: more room, and no door. */
  wide?: boolean;
  children: ReactNode;
}) {
  const { foot } = useFoot(language);
  useDocumentLanguage(language);
  return (
    <Front foot={foot} language={language} onLanguage={onLanguage} signIn={signIn}>
      {title ? (
        <Doorway title={title} intro={intro} wide={wide}>
          {children}
        </Doorway>
      ) : (
        children
      )}
    </Front>
  );
}
