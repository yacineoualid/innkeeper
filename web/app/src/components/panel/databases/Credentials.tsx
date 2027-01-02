// SPDX-License-Identifier: AGPL-3.0-only

import type { DatabaseEngine } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { connectionUrl } from "../../../lib/databases.ts";
import { CopyField } from "../CopyField.tsx";

/** A password shown once, with what an app needs to connect. */
export interface Credentials {
  user: string;
  password: string;
  engine: DatabaseEngine;
  host: string;
  port: number;
  database?: string;
}

/** What an app needs to connect. The password is there once. */
export function CredentialsNotice({
  credentials: c,
  onDone,
}: {
  credentials: Credentials;
  onDone: () => void;
}) {
  const url = connectionUrl(c.engine, c.user, c.password, c.port, c.database);
  return (
    <Notice tone="info">
      <div className="flex flex-col gap-3">
        <p>
          The password of <strong>{c.user}</strong> is shown only now: we keep only what the
          database checks it against. Copy it into the site's settings. You can set a new one later.
        </p>
        <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
          <dt className="text-fg-muted">User</dt>
          <dd className="font-mono text-xs leading-5">{c.user}</dd>
          {c.database && (
            <>
              <dt className="text-fg-muted">Database</dt>
              <dd className="font-mono text-xs leading-5">{c.database}</dd>
            </>
          )}
          <dt className="text-fg-muted">Host</dt>
          <dd className="font-mono text-xs leading-5">
            {c.host}, port {c.port}
          </dd>
        </dl>
        <CopyField label="Password" value={c.password} />
        <CopyField label="Connection URL" value={url} />
        <div>
          <Button onClick={onDone}>Done</Button>
        </div>
      </div>
    </Notice>
  );
}
