// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { ReportPageService } from "@innkeeper/api";
import { Link } from "@tanstack/react-router";
import { cancelLanguage } from "../lib/cancelWords.ts";
import { reportWords } from "../lib/reportWords.ts";

/** Leads to the page on which anybody reports something that is hosted here (ADR-0052). */
export function ReportLink() {
  const { data } = useQuery(ReportPageService.method.readReportPage, undefined, {
    staleTime: Number.POSITIVE_INFINITY,
  });
  if (!data?.offered) return null;
  const language = cancelLanguage(data.language);
  return (
    <Link
      to="/report"
      lang={language}
      className="text-sm font-medium underline underline-offset-4 hover:text-primary-fg"
    >
      {reportWords[language].link}
    </Link>
  );
}
