// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ContainerApp,
  ContainerAppService,
  ProcessKind,
  type RegistryLogin,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, EmptyState, Field, Notice } from "@innkeeper/ui";
import { Container, Plus } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { appFolder, appVolumes } from "../../lib/containers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeProcessState, processRefreshInterval } from "../../lib/processes.ts";
import { ContainerAppForm } from "./ContainerAppForm.tsx";
import { NoEffect, Services } from "./ContainerServices.tsx";
import { LastOutput } from "./LastOutput.tsx";

/**
 * A project's container apps: Compose files whose services its server runs
 * (ADR-0026), and the project's logins for image registries.
 */
export function ContainerAppsCard({
  projectId,
  canManage,
}: {
  projectId: string;
  canManage: boolean;
}) {
  const { data, error, isPending, refetch } = useQuery(
    ContainerAppService.method.listContainerApps,
    { projectId },
    { refetchInterval: (query) => processRefreshInterval(query.state.data?.apps ?? []) },
  );
  const [creating, setCreating] = useState(false);
  const apps = data?.apps ?? [];
  return (
    <Card
      title="Container apps"
      actions={
        canManage &&
        data &&
        !creating && (
          <Button onClick={() => setCreating(true)}>
            <Plus aria-hidden size={14} />
            New container app
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {creating && (
          <ContainerAppForm
            projectId={projectId}
            onClose={() => setCreating(false)}
            onDone={async () => {
              await refetch();
              setCreating(false);
            }}
          />
        )}
        {data && apps.length === 0 && !creating && (
          <EmptyState icon={<Container size={28} />} title="No container apps yet">
            Paste an app's Compose file: its services run as containers, as the project's user.
          </EmptyState>
        )}
        {apps.length > 0 && (
          <ul aria-label="Container apps" className="divide-y divide-line">
            {apps.map((a) => (
              <ContainerAppItem
                key={a.id}
                app={a}
                projectId={projectId}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
        {data && (
          <RegistryLogins
            projectId={projectId}
            logins={data.registryLogins}
            canManage={canManage}
            onChange={refetch}
          />
        )}
      </div>
    </Card>
  );
}

function ContainerAppItem({
  app,
  projectId,
  canManage,
  onChange,
}: {
  app: ContainerApp;
  projectId: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [editing, setEditing] = useState(false);
  const [showFile, setShowFile] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [deleteVolumes, setDeleteVolumes] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone, detail, output } = describeProcessState({ ...app, kind: ProcessKind.WEB });
  const volumes = appVolumes(app.services);

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ContainerAppService, transport).removeContainerApp({
        id: app.id,
        deleteVolumes,
      });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  if (editing) {
    return (
      <li className="py-3">
        <ContainerAppForm
          projectId={projectId}
          app={app}
          onClose={() => setEditing(false)}
          onDone={async () => {
            await onChange();
            setEditing(false);
          }}
        />
      </li>
    );
  }
  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium break-all">{app.name}</h3>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {canManage ? (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setEditing(true)} aria-label={`Change ${app.name}`}>
              Change
            </Button>
            {!removing && (
              <Button onClick={() => setRemoving(true)} aria-label={`Remove ${app.name}`}>
                Remove
              </Button>
            )}
          </div>
        ) : (
          <Button
            onClick={() => setShowFile((v) => !v)}
            aria-expanded={showFile}
            aria-label={`Compose file of ${app.name}`}
          >
            Compose file
          </Button>
        )}
      </div>
      {detail && <p className="text-sm text-fg-muted">{detail}</p>}
      <LastOutput lines={output} />
      <Services app={app.name} services={app.services} />
      <NoEffect findings={app.findings} />
      {showFile && (
        <pre className="max-h-96 overflow-auto rounded-md border border-line bg-canvas p-2 font-mono text-xs">
          {app.file}
        </pre>
      )}
      {removing && (
        <div className="flex flex-col gap-3 rounded-lg border border-line p-3">
          <p className="text-sm">
            Its containers stop, and the server removes them. Its folder,{" "}
            <span className="font-mono text-xs break-all">{appFolder(app.name, "")}</span>, stays.
          </p>
          {volumes.length > 0 && (
            <Checkbox
              label={`Delete its data too: ${volumes.join(", ")}`}
              hint="Deleted volumes cannot be brought back. Kept ones are there again for an app of the same name."
              checked={deleteVolumes}
              onChange={(e) => setDeleteVolumes(e.target.checked)}
            />
          )}
          <div className="flex flex-wrap gap-2">
            <Button variant="danger" busy={busy} onClick={() => void remove()}>
              {deleteVolumes ? `Remove ${app.name} and its data` : `Remove ${app.name}`}
            </Button>
            <Button onClick={() => setRemoving(false)} disabled={busy}>
              Keep
            </Button>
          </div>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

/** The project's logins for image registries. */
function RegistryLogins({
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
  const titleId = useId();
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
    <section
      aria-labelledby={titleId}
      className="flex flex-col gap-3 rounded-lg border border-line p-3"
    >
      <h4 id={titleId} className="text-sm font-medium">
        Registry logins
      </h4>
      <p className="text-sm text-fg-muted">
        For private images, and for Docker Hub's higher download limit.
      </p>
      {logins.length > 0 && (
        <ul
          aria-labelledby={titleId}
          className="flex flex-col divide-y divide-line border-t border-line text-sm"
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
          className="flex flex-col gap-3"
        >
          <div className="grid gap-3 sm:grid-cols-3">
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
