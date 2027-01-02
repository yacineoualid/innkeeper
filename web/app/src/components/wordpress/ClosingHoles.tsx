// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { WordPressService } from "@innkeeper/api";
import { Card, Notice, Switch } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

/** What the host says for all sites about known holes, and how the list of them is (ADR-0089). */
export function ClosingHoles({ canManage }: { canManage: boolean }) {
  const client = createClient(WordPressService, useTransport());
  const { data, error, refetch } = useQuery(WordPressService.method.getKnownHoles);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();

  async function set(closesEverywhere: boolean) {
    setBusy(true);
    setProblem(undefined);
    try {
      await client.setClosingHoles({ closesEverywhere });
      await refetch();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  return (
    <Card title="Known holes">
      <div className="flex flex-col gap-3">
        <Switch
          label="Close holes that anybody can use on all sites, within the hour"
          checked={data.closesEverywhere}
          disabled={!canManage || busy}
          onChange={(on) => void set(on)}
        />
        <p className="max-w-prose text-fg-muted">
          Without it, this is done for the sites whose people have turned it on. The update is tried
          on a copy first, and nothing else is updated with it. Those who look after the site get an
          email.
        </p>
        {problem && <Notice tone="danger">{problem}</Notice>}
        {!data.madeAt ? (
          <Notice tone="info" title="There is no list of known holes yet">
            {data.problem
              ? `${data.problem}. Innkeeper asks again within the hour.`
              : "Innkeeper asks for it within ten minutes of its start, and every three hours from then on."}{" "}
            Until then, nobody knows of any hole.
          </Notice>
        ) : data.old ? (
          <Notice tone="warning" title="The list of known holes is old">
            It is of {formatTime(data.madeAt)}, so newer holes are missing.
            {data.problem && ` ${data.problem}.`}
          </Notice>
        ) : (
          <p className="text-xs text-fg-muted">
            By the public list of holes (CVE), as of{" "}
            {timestampDate(data.madeAt).toLocaleString("en-GB", {
              dateStyle: "medium",
              timeStyle: "short",
            })}
            . Paid plugins are known less well, so a site without an entry is no promise.
          </p>
        )}
      </div>
    </Card>
  );
}
