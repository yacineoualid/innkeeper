// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ComposeFindingKind,
  ComposeFindingSchema,
  ContainerServiceState,
  ImageUpdateState,
  ProcessState,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  appFolder,
  appVolumes,
  containerRefreshInterval,
  describeImage,
  describeImageUpdate,
  describeServiceState,
  describeVolumes,
  looksSecret,
  noEffectFindings,
  outputOwner,
  refusedFindings,
  shortImage,
  toldByServices,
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

describe("services' states", () => {
  const { UNSPECIFIED, RUNNING, RESTARTING, FAILED, WAITING, STOPPED } = ContainerServiceState;
  it("has a label for each but the one not known yet", () => {
    for (const state of Object.values(ContainerServiceState)) {
      if (typeof state === "number")
        expect(describeServiceState(state) === undefined).toBe(state === UNSPECIFIED);
    }
  });

  it("finds whose output came with the app's message", () => {
    const db = { name: "db", state: RESTARTING };
    expect(outputOwner([db, { name: "web", state: FAILED }])).toBe("web");
    expect(outputOwner([{ name: "a", state: RUNNING }, db])).toBe("db");
    expect(outputOwner([{ name: "a", state: RUNNING }])).toBeUndefined();
  });

  it("says a problem once, where it is", () => {
    const services = [{ message: "it waits for db to start" }];
    expect(toldByServices({ reason: "Waiting", services })).toBe(true);
    expect(toldByServices({ reason: "Downloading", services })).toBe(false);
    // An agent that says nothing of the services.
    expect(toldByServices({ reason: "Waiting", services: [{ message: "" }] })).toBe(false);
  });

  it("refreshes often while something starts or stops", () => {
    const app = (state: ProcessState, reason: string, service: ContainerServiceState) => [
      { state, reason, services: [{ state: service }] },
    ];
    expect(containerRefreshInterval([])).toBe(15_000);
    expect(containerRefreshInterval(app(ProcessState.READY, "", RUNNING))).toBe(15_000);
    expect(containerRefreshInterval(app(ProcessState.FAILED, "ServiceStopped", FAILED))).toBe(
      15_000,
    );
    expect(containerRefreshInterval(app(ProcessState.APPLYING, "", RUNNING))).toBe(3_000);
    expect(containerRefreshInterval(app(ProcessState.DEGRADED, "Downloading", STOPPED))).toBe(
      3_000,
    );
    expect(containerRefreshInterval(app(ProcessState.DEGRADED, "Waiting", WAITING))).toBe(3_000);
  });

  it("names volumes with the sizes that are known", () => {
    expect(describeVolumes(["data", "new"], [{ name: "data", sizeBytes: 1536n }])).toBe(
      "data (1.5 KiB), new",
    );
    expect(describeVolumes(["data"])).toBe("data");
  });
});

describe("images", () => {
  const at = timestampFromDate(new Date("2026-12-01T12:00:00Z"));
  it("shortens a digest, and says when the image was made", () => {
    const imageDigest = `sha256:${"0123456789abcdef".repeat(4)}`;
    expect(describeImage({ imageDigest, imageCreatedAt: at })).toBe(
      "sha256:0123456789ab, made December 1, 2026",
    );
    expect(describeImage({ imageDigest, imageCreatedAt: undefined })).toBe("sha256:0123456789ab");
    expect(describeImage({ imageDigest: "", imageCreatedAt: undefined })).toBe("");
  });

  it("says how an update went", () => {
    const { RUNNING, DONE, FAILED, UNSPECIFIED } = ImageUpdateState;
    const u = (state: ImageUpdateState, services: string[] = [], message = "") =>
      describeImageUpdate({ state, at, services, message });
    expect(describeImageUpdate(undefined)).toBeUndefined();
    expect(u(UNSPECIFIED)).toBeUndefined();
    expect(u(RUNNING)?.tone).toBe("info");
    expect(u(DONE)?.text).toMatch(/^The app has the newest images, checked Dec 1, 2026/);
    expect(u(DONE, ["db", "web"])?.text).toMatch(/^Newer images for db, web, Dec 1, 2026/);
    const failed = u(FAILED, [], "the registry refused nginx:1");
    expect(failed?.tone).toBe("danger");
    expect(failed?.text).toMatch(/runs on with those it had\. The registry refused nginx:1\.$/);
    expect(
      containerRefreshInterval([
        { state: ProcessState.READY, reason: "", services: [], imageUpdate: { state: RUNNING } },
      ]),
    ).toBe(3_000);
  });
});
