// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Site, SiteLog, SiteService } from "@innkeeper/api";
import { Button, Notice, SegmentedControl } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

type LogChoice = "access" | "error";

/**
 * The end of a PHP site's access or error log, read from its server when
 * asked (ADR-0022): the latest lines, and a button to fetch them again.
 */
export function SiteLogs({ site }: { site: Site }) {
  const [log, setLog] = useState<LogChoice>("error");
  const { data, error, isFetching, refetch } = useQuery(
    SiteService.method.readSiteLog,
    { siteId: site.id, log: log === "access" ? SiteLog.ACCESS : SiteLog.ERROR, lines: 100 },
    { refetchOnWindowFocus: false, retry: false },
  );
  const name = log === "access" ? "Access log" : "Error log";
  return (
    <section
      aria-label={`Logs of ${site.name}`}
      className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-5 sm:p-6"
    >
      <div className="flex flex-wrap items-end justify-between gap-3">
        <SegmentedControl
          legend="Log"
          hideLegend
          name={`log-${site.id}`}
          options={[
            { value: "error", label: "Errors" },
            { value: "access", label: "Requests" },
          ]}
          value={log}
          onChange={setLog}
        />
        <Button busy={isFetching} onClick={() => void refetch()}>
          Fetch again
        </Button>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && data.lines.length === 0 && <p className="text-sm text-fg-muted">No lines yet.</p>}
      {data && data.lines.length > 0 && (
        <section
          aria-label={`${name} of ${site.name}`}
          // The log scrolls, so it takes focus to scroll by keyboard.
          // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling region must be focusable.
          tabIndex={0}
          className="max-h-96 overflow-auto rounded-md bg-canvas p-3 focus-visible:outline-2 focus-visible:outline-focus"
        >
          <pre className="font-mono text-xs whitespace-pre-wrap break-all">
            {data.lines.join("\n")}
          </pre>
        </section>
      )}
      {data && (
        <p className="text-xs text-fg-muted">
          {data.truncated ? `The latest ${data.lines.length} lines` : "Every line"}, read{" "}
          {formatTime(data.readAt)}. Logs are kept 14 days.
        </p>
      )}
    </section>
  );
}
