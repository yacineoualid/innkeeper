// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ContainerApp,
  ContainerAppService,
  ImageUpdateState,
  ProcessKind,
  type RegistryLogin,
  SiteService,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, EmptyState, Field, Notice } from "@innkeeper/ui";
import { Container, Plus } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { sitesOf } from "../../lib/catalogue.ts";
import {
  appFolder,
  appVolumes,
  containerRefreshInterval,
  describeImageUpdate,
  describeVolumes,
  outputOwner,
  toldByServices,
} from "../../lib/containers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeProcessState } from "../../lib/processes.ts";
import { CatalogueOrigin } from "./CatalogueOrigin.tsx";
import { ContainerAppForm } from "./ContainerAppForm.tsx";
import { NoEffect } from "./ContainerServices.tsx";
import { LastOutput } from "./LastOutput.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { RunningServices } from "./RunningServices.tsx";

/** How long after a restart or an update the services' states are refreshed often. */
const watchTime = 15_000;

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
  // A restart shows a moment after its server took it on.
  const watchUntil = useRef(0);
  const { data, error, isPending, refetch } = useQuery(
    ContainerAppService.method.listContainerApps,
    { projectId },
    {
      refetchInterval: (query) =>
        Date.now() < watchUntil.current
          ? 2_000
          : containerRefreshInterval(query.state.data?.apps ?? []),
    },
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
                onRestart={() => {
                  watchUntil.current = Date.now() + watchTime;
                }}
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
  onRestart,
}: {
  app: ContainerApp;
  projectId: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onRestart: () => void;
}) {
  const transport = useTransport();
  const [editing, setEditing] = useState(false);
  const [showFile, setShowFile] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [deleteVolumes, setDeleteVolumes] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone, detail, output } = describeProcessState({ ...app, kind: ProcessKind.WEB });
  const outputOf = outputOwner(app.services);
  const update = describeImageUpdate(app.imageUpdate);
  const volumes = appVolumes(app.services);
  // The sites that lead to it, which go with it.
  const listed = useQuery(SiteService.method.listSites, { projectId });
  const sites = sitesOf(listed.data?.sites ?? [], app.id);
  // From the app's server, when it answers (ADR-0022).
  const sizes = useQuery(
    ContainerAppService.method.readVolumeSizes,
    { id: app.id },
    {
      enabled: removing && volumes.length > 0,
      staleTime: 0,
      retry: false,
      refetchOnWindowFocus: false,
    },
  );

  /** Starts, stops or restarts the app, restarts one of its services, or updates its images. */
  async function control(action: "start" | "stop" | "restart" | "update", service = "") {
    setBusy(true);
    setError(undefined);
    const client = createClient(ContainerAppService, transport);
    try {
      if (action === "start") await client.startContainerApp({ id: app.id });
      else if (action === "stop") await client.stopContainerApp({ id: app.id });
      else if (action === "update") {
        await client.updateContainerImages({ id: app.id });
        setUpdating(false);
        onRestart();
      } else {
        await client.restartContainerApp({ id: app.id, service });
        onRestart();
      }
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ContainerAppService, transport).removeContainerApp({
        id: app.id,
        deleteVolumes,
        removeSites: sites.length > 0,
      });
      await Promise.all([onChange(), sites.length > 0 && listed.refetch()]);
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
            {app.stopped ? (
              <Button
                busy={busy}
                onClick={() => void control("start")}
                aria-label={`Start ${app.name}`}
              >
                Start
              </Button>
            ) : (
              <>
                <Button
                  busy={busy}
                  onClick={() => void control("stop")}
                  aria-label={`Stop ${app.name}`}
                >
                  Stop
                </Button>
                <Button
                  busy={busy}
                  onClick={() => void control("restart")}
                  aria-label={`Restart ${app.name}`}
                >
                  Restart
                </Button>
                {!updating && (
                  <Button
                    disabled={busy || app.imageUpdate?.state === ImageUpdateState.RUNNING}
                    onClick={() => setUpdating(true)}
                    aria-label={`Update the images of ${app.name}`}
                  >
                    Update images
                  </Button>
                )}
              </>
            )}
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
      {detail && !toldByServices(app) && <p className="text-sm text-fg-muted">{detail}</p>}
      <CatalogueOrigin
        app={app}
        site={sites[0]}
        canManage={canManage}
        onChange={onChange}
        onSiteChange={listed.refetch}
      />
      {!outputOf && <LastOutput lines={output} />}
      {updating && !app.stopped && (
        <div className="flex flex-col gap-3 rounded-lg border border-line p-3">
          <p className="text-sm">
            The server downloads the newest image of each tag in the file, and starts the services
            that get a newer one again. A new version can change an app's data for good:{" "}
            <SectionLink projectId={projectId} section="backups">
              back the project up
            </SectionLink>{" "}
            first.
          </p>
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" busy={busy} onClick={() => void control("update")}>
              Update the images of {app.name}
            </Button>
            <Button onClick={() => setUpdating(false)} disabled={busy}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {update && <Notice tone={update.tone}>{update.text}</Notice>}
      <RunningServices
        app={app}
        output={output}
        outputOf={outputOf}
        busy={busy}
        onRestart={
          canManage && !app.stopped ? (service) => void control("restart", service) : undefined
        }
      />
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
            {sites.length > 0 &&
              ` ${sites.length === 1 ? "The site" : "The sites"} ${sites.map((s) => s.name).join(", ")}, which ${sites.length === 1 ? "leads" : "lead"} to it, ${sites.length === 1 ? "goes" : "go"} too.`}
          </p>
          {volumes.length > 0 && (
            <Checkbox
              label={`Delete its data too: ${describeVolumes(volumes, sizes.data?.volumes)}`}
              hint={
                app.catalog
                  ? "Deleted volumes cannot be brought back. Kept ones stay on the server, but a new installation gets other passwords and cannot open them."
                  : "Deleted volumes cannot be brought back. Kept ones are there again for an app of the same name."
              }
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
