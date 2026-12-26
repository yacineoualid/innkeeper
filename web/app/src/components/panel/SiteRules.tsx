// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Site, type SiteRules, SiteRulesSchema, SiteService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { SiteAccessCard } from "./SiteAccess.tsx";
import { SiteErrorPagesCard, SiteHeadersCard } from "./SiteAnswers.tsx";
import { SiteFilterCard } from "./SiteFilter.tsx";
import { SiteRedirectsCard } from "./SiteRedirects.tsx";

/** Saves the rules with some parts changed; false if the server refuses them. */
export type SaveRules = (part: Partial<Omit<SiteRules, "$typeName">>) => Promise<boolean>;

/** What each part of the page gets. */
export interface RulesPart {
  site: Site;
  rules: SiteRules;
  canManage: boolean;
  busy: boolean;
  save: SaveRules;
}

/** What the server does with a site's requests before the site sees them (ADR-0040). */
export function SiteRulesPage({
  site,
  canManage,
  onBack,
}: {
  site: Site;
  canManage: boolean;
  onBack: () => void;
}) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(SiteService.method.getSiteRules, {
    siteId: site.id,
  });
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const rules = data?.rules ?? create(SiteRulesSchema);

  const save: SaveRules = async (part) => {
    if (!data) return false;
    setBusy(true);
    setProblem(undefined);
    try {
      await createClient(SiteService, transport).setSiteRules({
        siteId: site.id,
        rules: { ...rules, ...part },
        version: data.version,
      });
      await refetch();
      return true;
    } catch (e) {
      setProblem(errorMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const part: RulesPart = { site, rules, canManage, busy, save };
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <div>
          <Button variant="ghost" onClick={onBack}>
            All sites
          </Button>
        </div>
        <h2 className="text-xl font-semibold break-all">Rules of {site.name}</h2>
        <p className="text-sm text-fg-muted">
          The server follows them before the site sees a request, within seconds of a change, and
          for all names of the site.
        </p>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {problem && <Notice tone="danger">{problem}</Notice>}
      {data && (
        <>
          <SiteRedirectsCard {...part} />
          <SiteAccessCard {...part} />
          <SiteFilterCard {...part} />
          <SiteHeadersCard {...part} />
          <SiteErrorPagesCard {...part} />
        </>
      )}
    </div>
  );
}
