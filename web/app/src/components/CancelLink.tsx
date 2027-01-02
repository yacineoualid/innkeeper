// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CancellationService } from "@innkeeper/api";
import { Link } from "@tanstack/react-router";
import { cancelLanguage, cancelWords } from "../lib/cancelWords.ts";

/**
 * Leads to the page on which people end contracts, at the foot of what customers see. It is
 * always there, whether or not somebody is signed in, as § 312k BGB asks for.
 */
export function CancelLink() {
  const { data } = useQuery(CancellationService.method.readCancellationPage, undefined, {
    staleTime: Number.POSITIVE_INFINITY,
  });
  if (!data?.offered) return null;
  const language = cancelLanguage(data.language);
  return (
    <Link
      to="/cancel"
      lang={language}
      className="text-sm font-medium underline underline-offset-4 hover:text-primary-fg"
    >
      {cancelWords[language].title}
    </Link>
  );
}
