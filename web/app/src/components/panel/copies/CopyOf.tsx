// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Site, SiteService, WordPressService } from "@innkeeper/api";
import { Button, buttonClasses, Card, Notice, Spinner } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { useState } from "react";
import { describeCopying } from "../../../lib/catalogue.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { addressOf, atWhen } from "../../../lib/glance.ts";
import { projectPath, siteParams } from "../../../lib/projects.ts";
import { paymentsText } from "../../../lib/siteCopies.ts";
import { serverHasSite } from "../../../lib/sites.ts";
import { useAsking } from "../add/BeingMade.tsx";
import { OpenClosedSite } from "../ClosedSite.tsx";
import { InstallationProgress } from "../InstallationProgress.tsx";

const inline = "underline underline-offset-4 [overflow-wrap:anywhere]";

/** A copy that is being made, or could not be. */
export function CopyBeingMade({
  site,
  canManage,
  onChange,
  children,
}: {
  site: Site;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  /** Its removal. */
  children?: ReactNode;
}) {
  const name = site.copy?.ofSiteName ?? "";
  const { failed, text } = describeCopying(site);
  return (
    <section
      aria-label={`A copy of ${name}`}
      className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5 sm:p-8"
    >
      <div role="status">
        <h1 className="text-2xl font-semibold tracking-tight [overflow-wrap:anywhere]">
          {failed ? `${name} could not be copied` : `A copy of ${name} is being made`}
        </h1>
        {!failed && (
          <p className="mt-1.5 flex items-center gap-2 text-fg-muted">
            <Spinner size={16} />
            {text}
          </p>
        )}
      </div>
      {failed ? (
        <InstallationProgress site={site} canManage={canManage} onChange={onChange} />
      ) : (
        <p className="max-w-prose text-fg-muted">
          You can go on with something else. {name} works as always, and nobody can see the copy.
        </p>
      )}
      {children && <div>{children}</div>}
    </section>
  );
}

/** What a copy is, what it does not do, and the way of its changes to the live site (ADR-0087). */
export function CopyOf({
  site,
  canManage,
  onChange,
}: {
  site: Site;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(SiteService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // So that its address has its certificate before somebody opens it.
  useAsking(site, canManage);
  // The card below asks for the same, once.
  const held = useQuery(
    WordPressService.method.readWordPress,
    { siteId: site.id },
    {
      enabled: serverHasSite(site),
      retry: false,
      staleTime: 5 * 60_000,
      refetchOnWindowFocus: false,
    },
  ).data?.wordpress?.held;
  const { copy } = site;
  if (!copy) return null;
  const address = addressOf(site);

  async function setLock(locked: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      await client.setSiteLock({ siteId: site.id, locked });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const mails = held?.mails ?? 0;
  return (
    <Card
      title={`A copy of ${copy.ofSiteName}${copy.madeAt ? `, made ${atWhen(timestampDate(copy.madeAt))}` : ""}`}
      actions={
        copy.ofSiteId && (
          <Link
            to={projectPath}
            params={siteParams({ projectId: site.projectId, name: copy.ofSiteName })}
            className="text-sm underline underline-offset-4"
          >
            Go to {copy.ofSiteName}
          </Link>
        )
      }
    >
      <div className="flex flex-col gap-4">
        <ul className="flex list-disc flex-col gap-1.5 ps-5">
          <li>
            {site.locked
              ? "Only you see it, and those who look after this project with you."
              : "It is open to everybody who knows its address. It asks search engines to leave it out."}
          </li>
          <li>
            It sends no mail.{" "}
            {canManage && mails > 0 && (
              <Link to={projectPath} params={siteParams(site, "kept-mail")} className={inline}>
                {mails === 1 ? "Read the one that it kept" : `Read the ${mails} that it kept`}
              </Link>
            )}
          </li>
          <li>Its jobs rest, such as updates at night, and payments that come each month.</li>
          {paymentsText(held?.paymentsInTest ?? [], held?.paymentsHeld ?? []).map((t) => (
            <li key={t}>{t}</li>
          ))}
        </ul>
        {!copy.ofSiteId && (
          <Notice tone="warning">
            {copy.ofSiteName} is gone, so nothing can go there from here any more.
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap items-start gap-2.5">
          {copy.ofSiteId && (
            <Link to={projectPath} params={siteParams(site, "changes")} className={buttonClasses()}>
              {canManage ? `Bring changes to ${copy.ofSiteName}` : "See what was changed"}
            </Link>
          )}
          {canManage &&
            (site.locked ? (
              <OpenClosedSite site={site} label="Look at the copy" />
            ) : (
              address && (
                <a
                  href={`https://${address}/`}
                  target="_blank"
                  rel="noreferrer"
                  className={buttonClasses()}
                >
                  Look at the copy
                </a>
              )
            ))}
          {canManage && (
            <Button busy={busy} onClick={() => void setLock(!site.locked)}>
              {site.locked ? "Open it to everybody" : "Close it again"}
            </Button>
          )}
        </div>
      </div>
    </Card>
  );
}
