// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type EnvironmentVariable, ProcessService } from "@innkeeper/api";
import { Button, Checkbox, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatTime } from "../../../lib/format.ts";
import { checkVariableName } from "../../../lib/processes.ts";

/** The variables of the project's environment or of one process's own. */
export function Environment({
  title,
  projectId,
  processId,
  variables,
  canManage,
  onChange,
}: {
  title: string;
  projectId: string;
  processId?: string;
  variables: EnvironmentVariable[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [secret, setSecret] = useState(false);
  const [nameError, setNameError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const client = createClient(ProcessService, transport);

  async function set(event: FormEvent) {
    event.preventDefault();
    const n = checkVariableName(name);
    setNameError(n);
    setError(undefined);
    if (n) return;
    setBusy(true);
    try {
      await client.setEnvironmentVariable({
        projectId,
        processId: processId ?? "",
        name,
        value,
        secret,
      });
      setName("");
      setValue("");
      setSecret(false);
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function remove(variable: string) {
    setError(undefined);
    try {
      await client.removeEnvironmentVariable({
        projectId,
        processId: processId ?? "",
        name: variable,
      });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    }
  }

  return (
    <section aria-label={title} className="flex flex-col gap-4">
      {variables.length === 0 ? (
        <p className="text-sm text-fg-muted">No variables yet.</p>
      ) : (
        <ul
          aria-label={`Variables: ${title}`}
          className="flex flex-col divide-y divide-line border-y border-line text-sm"
        >
          {variables.map((v) => (
            <li key={v.name} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
              <div className="min-w-0">
                <span className="font-mono text-xs font-medium">{v.name}</span>{" "}
                {v.secret ? (
                  <span className="text-xs text-fg-muted">
                    secret, set {formatTime(v.updatedAt)}
                  </span>
                ) : (
                  <span className="font-mono text-xs break-all text-fg-muted">= {v.value}</span>
                )}
              </div>
              {canManage && (
                <Button
                  variant="ghost"
                  onClick={() => void remove(v.name)}
                  aria-label={`Remove ${v.name}`}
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
          aria-label={`New variable: ${title}`}
          onSubmit={(e) => void set(e)}
          noValidate
          className="flex flex-col gap-3 rounded-md border border-line p-4"
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <Field
              label="Name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              error={nameError}
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="Value"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              type={secret ? "password" : "text"}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          <Checkbox
            label="Secret"
            hint="Sealed, and never shown again. Setting a name that is there replaces its value."
            checked={secret}
            onChange={(e) => setSecret(e.target.checked)}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          <div>
            <Button type="submit" busy={busy}>
              Set variable
            </Button>
          </div>
        </form>
      )}
    </section>
  );
}
