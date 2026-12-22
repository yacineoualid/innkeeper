// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { CatalogService, type ContainerApp, type Site } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { describeUpgrade, siteAddress } from "../../lib/catalogue.ts";
import { type DiffLine, diffLines } from "../../lib/diff.ts";
import { errorMessage } from "../../lib/errors.ts";
import { ClosedSiteActions } from "./ClosedSite.tsx";

/**
 * Where in the catalogue a container app comes from: how to set it up while
 * its site is closed to visitors, where its owner signs in afterwards, and
 * the catalogue's newer file if there is one.
 */
export function CatalogueOrigin({
  app,
  site,
  canManage,
  onChange,
  onSiteChange,
}: {
  app: ContainerApp;
  /** The app's site; undefined without one. */
  site: Site | undefined;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onSiteChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [comparing, setComparing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const origin = app.catalog;
  if (!origin) return null;
  const upgrade = describeUpgrade(origin);
  const address = siteAddress(site);
  const setup = address && origin.setupPath ? address + origin.setupPath : undefined;

  async function apply() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(CatalogService, transport).upgradeCatalogApp({
        id: app.id,
        revision: origin?.upgrade?.revision ?? 0,
      });
      await onChange();
      setComparing(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <p className="text-sm text-fg-muted">
        {origin.name}, from the catalogue.
        {site?.locked && <> Closed to visitors until you open it to everyone. {origin.setupText}</>}
        {setup && !site?.locked && (
          <>
            {" "}
            Its owner signs in at{" "}
            <a
              href={setup}
              target="_blank"
              rel="noreferrer"
              className="break-all text-fg underline underline-offset-4"
            >
              {setup}
            </a>
            .
          </>
        )}
      </p>
      {site?.locked && canManage && address && (
        <ClosedSiteActions site={site} label="Open and set up" onChange={onSiteChange} />
      )}
      {upgrade && (
        <Notice
          tone="info"
          action={
            <Button
              onClick={() => setComparing((v) => !v)}
              aria-expanded={comparing}
              aria-label={`What changes in the file of ${app.name}`}
            >
              See what changes
            </Button>
          }
        >
          {upgrade.text}
        </Notice>
      )}
      {comparing && origin.upgrade && (
        <div className="flex flex-col gap-3 rounded-lg border border-line p-3">
          <Changes
            label={`Changes to the file of ${app.name}`}
            lines={diffLines(app.file, origin.upgrade.file)}
          />
          {upgrade?.canApply && canManage && (
            <>
              <p className="text-sm">
                The services that change start again. Your variables and data stay.
              </p>
              <div className="flex flex-wrap gap-2">
                <Button variant="primary" busy={busy} onClick={() => void apply()}>
                  Use the new file for {app.name}
                </Button>
                <Button onClick={() => setComparing(false)} disabled={busy}>
                  Cancel
                </Button>
              </div>
            </>
          )}
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      )}
    </>
  );
}

const marks: Record<DiffLine["kind"], { sign: string; says?: string; className: string }> = {
  same: { sign: " ", className: "text-fg-muted" },
  gap: { sign: " ", className: "text-fg-muted" },
  removed: { sign: "-", says: "Removed: ", className: "bg-danger-soft text-danger-fg" },
  added: { sign: "+", says: "Added: ", className: "bg-success-soft text-success-fg" },
};

function Changes({ label, lines }: { label: string; lines: DiffLine[] }) {
  return (
    <section
      aria-label={label}
      // Scrolls sideways, also from the keyboard.
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling region must take the focus
      tabIndex={0}
      className="max-h-96 overflow-auto rounded-md border border-line bg-canvas p-2 font-mono text-xs"
    >
      {lines.map((l, n) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the lines do not move
        <div key={n} className={`whitespace-pre ${marks[l.kind].className}`}>
          <span aria-hidden>{marks[l.kind].sign} </span>
          {marks[l.kind].says && <span className="sr-only">{marks[l.kind].says}</span>}
          {l.text}
        </div>
      ))}
    </section>
  );
}
