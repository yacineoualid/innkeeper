// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { ContainerBackendSchema, ProcessKind } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { backendsOf, routeBackendText, siteBackendKey, siteBackendText } from "./backends.ts";

const web = create(ContainerBackendSchema, {
  appId: "c1",
  service: "web",
  containerPort: 80,
  appName: "blog",
});

describe("backendsOf", () => {
  const list = backendsOf(
    [
      { id: "p1", name: "api", kind: ProcessKind.WEB, port: 20000 },
      { id: "p2", name: "queue", kind: ProcessKind.WORKER, port: 0 },
    ],
    [
      {
        id: "c1",
        name: "blog",
        services: [
          { name: "db", ports: [{ containerPort: 3306 }] },
          { name: "cron", ports: [] },
          { name: "web", ports: [{ containerPort: 80 }, { containerPort: 8025 }] },
        ],
      },
    ],
  );

  it("has the web apps, then the services' ports, with databases last", () => {
    expect(list.map((b) => b.label)).toEqual([
      "api (port 20000)",
      "blog: web (port 80)",
      "blog: web (port 8025)",
      "blog: db (port 3306)",
    ]);
    expect(list[0]?.ref).toEqual({ processId: "p1" });
    expect(list[1]?.ref).toEqual({
      container: { appId: "c1", service: "web", containerPort: 80 },
    });
  });

  it("finds a site's own app among them", () => {
    expect(siteBackendKey({ appProcessId: "", appContainer: web })).toBe(list[1]?.key);
    expect(siteBackendKey({ appProcessId: "p1", appContainer: undefined })).toBe(list[0]?.key);
    expect(siteBackendKey({ appProcessId: "", appContainer: undefined })).toBe("");
  });
});

describe("in words", () => {
  it("names the app that answers", () => {
    expect(siteBackendText({ appName: "blog", appContainer: web })).toBe(
      "the service web of the container app blog, on port 80",
    );
    expect(siteBackendText({ appName: "api", appContainer: undefined })).toBe("the web app api");
    expect(routeBackendText({ processName: "", container: web })).toContain("container app blog");
    expect(routeBackendText({ processName: "api", container: undefined })).toBe("the web app api");
  });
});
