// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { CatalogService, InstallationState, type Site } from "@innkeeper/api";
import { Button, Notice, Spinner } from "@innkeeper/ui";
import { useState } from "react";
import { describeInstallation } from "../../lib/catalogue.ts";
import { errorMessage } from "../../lib/errors.ts";
import { LastOutput } from "./LastOutput.tsx";

/** How far an app is on its way into a site (ADR-0027, decision 5), and another try if it failed. */
export function InstallationProgress({
  site,
  canManage,
  onChange,
}: {
  site: Site;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (!site.installation) return null;
  const { text, output } = describeInstallation(site.installation);

  async function retry() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(CatalogService, transport).retryInstallation({ siteId: site.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (site.installation.state !== InstallationState.FAILED) {
    return (
      <Notice tone="info">
        <span className="flex items-center gap-2">
          <Spinner size={16} />
          {text}
        </span>
      </Notice>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <Notice tone="danger">{text}</Notice>
      <LastOutput lines={output} />
      {canManage && (
        <div className="flex flex-wrap items-center gap-3">
          <Button busy={busy} aria-label={`Try again: ${site.name}`} onClick={() => void retry()}>
            Try again
          </Button>
          <p className="text-sm text-fg-muted">
            Or remove the site {site.name}: what was made for it goes too.
          </p>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
