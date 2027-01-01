// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { ContainerAppService, type RegistryLogin } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatTime } from "../../../lib/format.ts";

/** The project's logins for image registries. */
export function RegistryLogins({
  projectId,
  logins,
  canManage,
  onChange,
}: {
  projectId: string;
  logins: RegistryLogin[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [server, setServer] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const client = createClient(ContainerAppService, transport);

  async function change(action: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      await onChange();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function set(event: FormEvent) {
    event.preventDefault();
    if (await change(() => client.setRegistryLogin({ projectId, server, username, password }))) {
      setServer("");
      setUsername("");
      setPassword("");
    }
  }

  return (
    <section aria-label="Registry logins" className="flex flex-col gap-4">
      <p className="text-sm text-fg-muted">
        For private images, and for Docker Hub's higher download limit.
      </p>
      {logins.length > 0 && (
        <ul
          aria-label="Registry logins"
          className="flex flex-col divide-y divide-line border-y border-line text-sm"
        >
          {logins.map((l) => (
            <li key={l.server} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
              <div className="min-w-0 break-all">
                <span className="font-mono text-xs font-medium">{l.server}</span>{" "}
                <span className="text-xs text-fg-muted">
                  as {l.username}, set {formatTime(l.updatedAt)}
                </span>
              </div>
              {canManage && (
                <Button
                  variant="ghost"
                  disabled={busy}
                  onClick={() =>
                    void change(() => client.removeRegistryLogin({ projectId, server: l.server }))
                  }
                  aria-label={`Remove the login for ${l.server}`}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {canManage && (
        <form
          aria-label="New registry login"
          onSubmit={(e) => void set(e)}
          noValidate
          className="flex flex-col gap-3 rounded-md border border-line p-4"
        >
          <div className="flex flex-col gap-3">
            <Field
              label="Registry"
              value={server}
              onChange={(e) => setServer(e.target.value)}
              placeholder="docker.io"
              hint="Such as ghcr.io."
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="User name"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="Password or access token"
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              hint="Sealed, and never shown again."
              autoComplete="new-password"
            />
          </div>
          <div>
            <Button type="submit" busy={busy}>
              Set login
            </Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}
