// SPDX-License-Identifier: AGPL-3.0-only

import type { ComposeFinding, ComposeService } from "@innkeeper/api";
import {
  appFolder,
  describeImage,
  type FindingGroup,
  noEffectFindings,
  shortImage,
} from "../../lib/containers.ts";
import { sentence } from "../../lib/format.ts";

// What was read in a Compose file, for a saved app and for one that is
// being written.

/** The services of a file that is being written. */
export function Services({ app, services }: { app: string; services: ComposeService[] }) {
  return (
    <ul aria-label={app ? `Services of ${app}` : "Services"} className="flex flex-col gap-2">
      {services.map((s) => (
        <li key={s.name} className="rounded-lg border border-line p-3 text-sm">
          <p className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <ServiceName service={s} />
          </p>
          <ServiceDetails app={app} service={s} />
        </li>
      ))}
    </ul>
  );
}

export function ServiceName({ service: s }: { service: ComposeService }) {
  return (
    <>
      <span className="font-medium break-all">{s.name}</span>{" "}
      <span className="font-mono text-xs break-all text-fg-muted">{shortImage(s.image)}</span>
    </>
  );
}

/** A service's ports, volumes, and files from the home. */
export function ServiceDetails({ app, service: s }: { app: string; service: ComposeService }) {
  const image = describeImage(s);
  if (s.ports.length + s.volumes.length + s.folders.length === 0 && !image) return null;
  return (
    <dl className="mt-2 grid gap-x-4 gap-y-1 sm:grid-cols-[max-content_1fr]">
      {s.ports.length > 0 && (
        <>
          <dt className="text-fg-muted">{s.ports.length === 1 ? "Port" : "Ports"}</dt>
          <dd>
            {s.ports
              .map((p) =>
                p.port ? `${p.containerPort} (${p.port} on the server)` : p.containerPort,
              )
              .join(", ")}
          </dd>
        </>
      )}
      {s.volumes.length > 0 && (
        <>
          <dt className="text-fg-muted">{s.volumes.length === 1 ? "Volume" : "Volumes"}</dt>
          <dd className="break-all">{s.volumes.join(", ")}</dd>
        </>
      )}
      {s.folders.length > 0 && (
        <>
          <dt className="text-fg-muted">Files</dt>
          <dd className="font-mono text-xs leading-5 break-all">
            {s.folders.map((f) => appFolder(app || "<name>", f)).join(", ")}
          </dd>
        </>
      )}
      {image && (
        <>
          <dt className="text-fg-muted">Image</dt>
          <dd className="font-mono text-xs leading-5 break-all">{image}</dd>
        </>
      )}
    </dl>
  );
}

/** What in an app's file has no effect, folded away. */
export function NoEffect({ findings }: { findings: ComposeFinding[] }) {
  const groups = noEffectFindings(findings);
  if (groups.length === 0) return null;
  return (
    <details className="text-sm">
      <summary className="cursor-pointer rounded text-fg-muted focus-visible:outline-2 focus-visible:outline-focus">
        {groups.length === 1
          ? "One part of the file has no effect"
          : `${groups.length} parts of the file have no effect`}
      </summary>
      <Findings label="No effect" groups={groups} />
    </details>
  );
}

export function Findings({ label, groups }: { label: string; groups: FindingGroup[] }) {
  return (
    <ul aria-label={label} className="mt-2 flex list-disc flex-col gap-1.5 pl-5">
      {groups.map((g) => (
        <li key={`${g.services.join()}\n${g.key}\n${g.message}`}>
          {(g.key || g.services.length > 0) && (
            <>
              {g.key && <span className="font-mono text-xs font-medium break-all">{g.key}</span>}
              {g.services.length > 0 && (
                <span className="text-fg-muted">
                  {g.key ? " in " : "In "}
                  {g.services.join(", ")}
                </span>
              )}
              {": "}
            </>
          )}
          {sentence(g.message)}
        </li>
      ))}
    </ul>
  );
}
