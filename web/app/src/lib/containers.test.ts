// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { ComposeFindingKind, ComposeFindingSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  appFolder,
  appVolumes,
  looksSecret,
  noEffectFindings,
  refusedFindings,
  shortImage,
  variableChanges,
} from "./containers.ts";

describe("findings", () => {
  const f = (kind: ComposeFindingKind, service: string, key: string, message: string) =>
    create(ComposeFindingSchema, { kind, service, key, message });
  const findings = [
    f(ComposeFindingKind.REFUSED, "web", "privileged", "no"),
    f(ComposeFindingKind.NO_EFFECT, "web", "container_name", "named"),
    f(ComposeFindingKind.NO_EFFECT, "db", "container_name", "named"),
    f(ComposeFindingKind.NO_EFFECT, "", "networks", "one"),
    f(ComposeFindingKind.NO_EFFECT, "db", "networks", "one"),
  ];
  it("puts those that say the same of several services together", () => {
    expect(refusedFindings(findings)).toEqual([
      { services: ["web"], key: "privileged", message: "no" },
    ]);
    expect(noEffectFindings(findings)).toEqual([
      { services: ["web", "db"], key: "container_name", message: "named" },
      { services: [], key: "networks", message: "one" },
      { services: ["db"], key: "networks", message: "one" },
    ]);
  });
});

describe("names", () => {
  it("shortens Docker Hub's images only", () => {
    expect(shortImage("docker.io/library/postgres:16")).toBe("postgres:16");
    expect(shortImage("docker.io/bitnami/redis:7")).toBe("bitnami/redis:7");
    expect(shortImage("ghcr.io/library/x:1")).toBe("ghcr.io/library/x:1");
  });
  it("places an app's folders in the home", () => {
    expect(appFolder("blog", "config/nginx")).toBe("~/containers/blog/config/nginx");
    expect(appFolder("blog", "")).toBe("~/containers/blog");
  });
  it("lists each volume once", () => {
    expect(appVolumes([{ volumes: ["data", "cache"] }, { volumes: ["data"] }])).toEqual([
      "cache",
      "data",
    ]);
  });
  it("guesses which variables are secrets", () => {
    for (const name of ["DB_PASSWORD", "APP_KEY", "SESSION_SECRET", "GITHUB_TOKEN"])
      expect(looksSecret(name)).toBe(true);
    for (const name of ["DOMAIN", "TZ", "TAG"]) expect(looksSecret(name)).toBe(false);
  });
});

describe("variableChanges", () => {
  const saved = [
    { name: "SITE", value: "a.example", secret: false },
    { name: "PASSWORD", value: "", secret: true },
    { name: "OLD", value: "x", secret: false },
  ];
  it("sends nothing for what stayed the same", () => {
    expect(
      variableChanges(
        saved,
        {
          SITE: { value: "a.example", secret: false },
          PASSWORD: { value: "", secret: true },
          NEW: { value: "", secret: true },
        },
        [],
      ),
    ).toEqual({ setVariables: [], removeVariables: [] });
  });
  it("sets what changed, and removes a setting that was emptied", () => {
    expect(
      variableChanges(
        saved,
        {
          SITE: { value: "", secret: false },
          PASSWORD: { value: "new", secret: true },
          NEW: { value: "v", secret: false },
          OLD: { value: "x", secret: true },
        },
        [],
      ),
    ).toEqual({
      setVariables: [
        { name: "PASSWORD", value: "new", secret: true },
        { name: "NEW", value: "v", secret: false },
        { name: "OLD", value: "x", secret: true },
      ],
      removeVariables: ["SITE"],
    });
  });
  it("removes what someone removed, if it was saved", () => {
    expect(
      variableChanges(saved, { OLD: { value: "y", secret: false } }, ["OLD", "NEVER"]),
    ).toEqual({ setVariables: [], removeVariables: ["OLD"] });
  });
});
