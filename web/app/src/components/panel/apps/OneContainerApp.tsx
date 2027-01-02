// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ContainerApp,
  ContainerAppService,
  ImageUpdateState,
  ProcessKind,
  SiteService,
} from "@innkeeper/api";
import { Aside, Badge, Button, Checkbox, More, moreRow, Notice } from "@innkeeper/ui";
import { Download, FileCode, Pencil, Trash2 } from "lucide-react";
import { useRef, useState } from "react";
import { sitesOf } from "../../../lib/catalogue.ts";
import {
  appFolder,
  appVolumes,
  describeImageUpdate,
  describeVolumes,
  outputOwner,
  toldByServices,
} from "../../../lib/containers.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { describeProcessState } from "../../../lib/processes.ts";
import { howItRuns } from "../../../lib/runs.ts";
import { Opens } from "../../Opens.tsx";
import { CatalogueOrigin } from "../CatalogueOrigin.tsx";
import { ContainerAppForm } from "../ContainerAppForm.tsx";
import { NoEffect } from "../ContainerServices.tsx";
import { LastOutput } from "../LastOutput.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import { RunningServices } from "../RunningServices.tsx";

interface Of {
  app: ContainerApp | undefined;
  /** What it is, in a line. */
  what: string;
  projectId: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  /** Its services start again: the list looks more often for a while. */
  onRestart: () => void;
  onClose: () => void;
}

/** An app whose parts run in containers, at the side of the list (ADR-0026 and ADR-0082). */
export function OneContainerApp({ app, what, ...rest }: Of) {
  const [editing, setEditing] = useState(false);
  // The form knows whether something would be lost.
  const leave = useRef<() => void>(undefined);
  if (!app) return null;
  return (
    <Aside
      open
      wide={editing}
      title={app.name}
      description={what}
      onClose={() => (leave.current ?? rest.onClose)()}
    >
      {editing ? (
        <ContainerAppForm
          projectId={rest.projectId}
          app={app}
          leave={leave}
          onClose={() => setEditing(false)}
          onDone={async () => {
            await rest.onChange();
            setEditing(false);
          }}
        />
      ) : (
        <Parts key={app.id} app={app} {...rest} onEdit={() => setEditing(true)} />
      )}
    </Aside>
  );
}

function Parts({
  app,
  projectId,
  canManage,
  onChange,
  onRestart,
  onEdit,
  onClose,
}: Omit<Of, "app" | "what"> & { app: ContainerApp; onEdit: () => void }) {
  const transport = useTransport();
  const [open, setOpen] = useState<"newer" | "file" | "remove">();
  const toggle = (what: "newer" | "file" | "remove") => () =>
    setOpen(open === what ? undefined : what);
  const removing = open === "remove";
  const [deleteVolumes, setDeleteVolumes] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { tone, detail, output } = describeProcessState({ ...app, kind: ProcessKind.WEB });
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
        setOpen(undefined);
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
      onClose();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  const press = (action: "start" | "stop" | "restart", text: string) => (
    <Button
      size="md"
      busy={busy}
      onClick={() => void control(action)}
      aria-label={`${text}: ${app.name}`}
    >
      {text}
    </Button>
  );
  return (
    <>
      <div className="flex flex-col gap-3">
        <div>
          <Badge tone={tone}>{howItRuns(app).label}</Badge>
        </div>
        {detail && !toldByServices(app) && <p className="text-fg-muted">{detail}</p>}
        <CatalogueOrigin
          app={app}
          site={sites[0]}
          canManage={canManage}
          onChange={onChange}
          onSiteChange={listed.refetch}
        />
        {!outputOf && <LastOutput lines={output} />}
        {update && <Notice tone={update.tone}>{update.text}</Notice>}
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div className="flex flex-wrap gap-2.5">
            {app.stopped ? (
              press("start", "Start")
            ) : (
              <>
                {press("restart", "Restart")}
                {press("stop", "Stop")}
              </>
            )}
          </div>
        )}
      </div>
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
      <div className="divide-y divide-line border-y border-line">
        {canManage && !app.stopped && app.imageUpdate?.state !== ImageUpdateState.RUNNING && (
          <Opens
            icon={<Download size={20} />}
            title="Get newer images"
            says="The newest of each tag in its file"
            open={open === "newer"}
            onToggle={toggle("newer")}
          >
            <div className="flex flex-col gap-3">
              <p>
                The server downloads the newest image of each tag in the file, and starts the
                services that get a newer one again. A new version can change an app's data for
                good:{" "}
                <SectionLink projectId={projectId} section="backups">
                  back the project up
                </SectionLink>{" "}
                first.
              </p>
              <div>
                <Button variant="primary" busy={busy} onClick={() => void control("update")}>
                  Update the images of {app.name}
                </Button>
              </div>
            </div>
          </Opens>
        )}
        {canManage ? (
          <EditRow onEdit={onEdit} />
        ) : (
          <Opens
            icon={<FileCode size={20} />}
            title="Its Compose file"
            says="What its parts are, and how they run"
            open={open === "file"}
            onToggle={toggle("file")}
          >
            <pre className="max-h-96 overflow-auto rounded-md border border-line bg-canvas p-2 font-mono text-xs">
              {app.file}
            </pre>
          </Opens>
        )}
        {canManage && (
          <Opens
            icon={<Trash2 size={20} />}
            title="Remove it"
            says={volumes.length > 0 ? "It stops. Its data can stay" : "It stops. Its folder stays"}
            danger
            open={removing}
            onToggle={toggle("remove")}
          >
            <div className="flex flex-col gap-3">
              <p>
                Its containers stop, and the server removes them. Its folder,{" "}
                <span className="font-mono text-xs break-all">{appFolder(app.name, "")}</span>,
                stays.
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
                <Button onClick={() => setOpen(undefined)} disabled={busy}>
                  Keep it
                </Button>
              </div>
            </div>
          </Opens>
        )}
      </div>
    </>
  );
}

/** The file is long: its form has the whole side. */
function EditRow({ onEdit }: { onEdit: () => void }) {
  return (
    <button type="button" onClick={onEdit} className={moreRow}>
      <More icon={<Pencil size={20} />} title="Change its file">
        Its parts, and the variables in it
      </More>
    </button>
  );
}
