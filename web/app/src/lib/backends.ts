// SPDX-License-Identifier: AGPL-3.0-only

import {
  type ContainerApp,
  type ContainerBackend,
  type PathRoute,
  type Process,
  ProcessKind,
  type Site,
} from "@innkeeper/api";

// The apps that sites and path routes send requests to: web apps (ADR-0025)
// and the services of container apps that have a port (ADR-0026).

/** How the API names an app: one of the two. */
export type BackendRef =
  | { processId: string; container?: undefined }
  | {
      processId?: undefined;
      container: Pick<ContainerBackend, "appId" | "service" | "containerPort">;
    };

/** An app to choose. */
export interface Backend {
  /** A form's value for it. */
  key: string;
  label: string;
  kind: "web" | "container";
  ref: BackendRef;
}

const webKey = (id: string) => `web ${id}`;
const containerKey = (c: Pick<ContainerBackend, "appId" | "service" | "containerPort">) =>
  `container ${c.appId} ${c.service} ${c.containerPort}`;

// Ports whose programs do not speak HTTP: databases, caches and PHP-FPM.
const otherPorts = new Set([3306, 5432, 6379, 9000, 11211, 27017]);

/**
 * What can answer a site's requests: the project's web apps, then the ports
 * of its container apps' services. Ports that seldom speak HTTP come last,
 * so that a form does not start with a database.
 */
export function backendsOf(
  processes: Pick<Process, "id" | "name" | "kind" | "port">[],
  apps: (Pick<ContainerApp, "id" | "name"> & {
    services: {
      name: string;
      ports: { containerPort: number }[];
    }[];
  })[],
): Backend[] {
  const web = processes
    .filter((p) => p.kind === ProcessKind.WEB)
    .map(
      (p): Backend => ({
        key: webKey(p.id),
        label: `${p.name} (port ${p.port})`,
        kind: "web",
        ref: { processId: p.id },
      }),
    );
  const containers = apps
    .flatMap((a) =>
      a.services.flatMap((s) =>
        s.ports.map((p) => ({
          app: a.name,
          container: { appId: a.id, service: s.name, containerPort: p.containerPort },
        })),
      ),
    )
    .sort(
      (a, b) =>
        Number(otherPorts.has(a.container.containerPort)) -
        Number(otherPorts.has(b.container.containerPort)),
    )
    .map(
      ({ app, container }): Backend => ({
        key: containerKey(container),
        label: `${app}: ${container.service} (port ${container.containerPort})`,
        kind: "container",
        ref: { container },
      }),
    );
  return [...web, ...containers];
}

/** The form's value for the app that serves a site; "" if none does. */
export function siteBackendKey(site: Pick<Site, "appProcessId" | "appContainer">): string {
  if (site.appContainer) return containerKey(site.appContainer);
  return site.appProcessId ? webKey(site.appProcessId) : "";
}

const containerText = (c: ContainerBackend) =>
  `the service ${c.service} of the container app ${c.appName}, on port ${c.containerPort}`;

/** The app that serves a site, in words. */
export function siteBackendText(site: Pick<Site, "appName" | "appContainer">): string {
  return site.appContainer ? containerText(site.appContainer) : `the web app ${site.appName}`;
}

/** The app that a path route leads to, in words. */
export function routeBackendText(route: Pick<PathRoute, "processName" | "container">): string {
  return route.container ? containerText(route.container) : `the web app ${route.processName}`;
}
