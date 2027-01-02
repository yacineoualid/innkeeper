// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { NodeRole, NodeSchema, NodeStatus, OpenNeedSchema } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { ofSize } from "./monitor.ts";
import { nodeRoles } from "./nodes.ts";
import {
  aboutServers,
  failedWords,
  howServersAre,
  jobWords,
  lastsFor,
  serversFor,
  sizeWords,
} from "./servers.ts";

const { ONLINE, OFFLINE, REMOVED } = NodeStatus;
const node = (name: string, status = ONLINE, more: MessageInitShape<typeof NodeSchema> = {}) =>
  create(NodeSchema, { id: name, name, status, ...more });
const need = (link: string) => create(OpenNeedSchema, { id: link, link });

describe("what a server does", () => {
  it("is said in the words of people", () => {
    expect(jobWords([])).toBe("Nothing yet");
    expect(jobWords(nodeRoles.map((r) => r.role))).toBe("The panel, and everything else");
    expect(jobWords(serversFor.sites)).toBe("Websites, databases and mail");
    expect(jobWords(serversFor.names)).toBe("Domain names");
    expect(jobWords([NodeRole.DATABASE, NodeRole.CONTROL])).toBe("The panel and databases");
    // Without any sites it is a job of its own.
    expect(jobWords([NodeRole.EDGE])).toBe("What answers for sites");
  });

  it("names each role that there is", () => {
    for (const { role } of nodeRoles) expect(jobWords([role])).not.toBe("");
  });

  it("is beside how large it is", () => {
    const facts = { cpus: 1, memoryBytes: 2n * 1024n ** 3n };
    expect(sizeWords(node("a", ONLINE, { facts }))).toBe("1 processor and 2.0 GiB of memory");
    expect(sizeWords(node("a"))).toBe("");
  });
});

describe("how all servers are", () => {
  it("is a sentence, and another one if one of them needs a look", () => {
    const fills = [need("/console/servers/b/disk?path=%2F"), need("/console/support")];
    expect(howServersAre([], [])).toBe("");
    expect(howServersAre([node("a")], [])).toBe("One server, and it is there.");
    expect(howServersAre([node("b")], fills)).toBe("One server, and it is there. It needs a look.");
    expect(howServersAre([node("a", OFFLINE)], [])).toBe("a does not answer.");
    expect(howServersAre([node("a"), node("b")], [])).toBe("Both are there.");
    expect(howServersAre([node("a"), node("b"), node("c")], fills)).toBe(
      "All three are there. b needs a look.",
    );
    expect(howServersAre([node("a"), node("b"), node("c", REMOVED)], [])).toBe("Both are there.");
    expect(howServersAre([node("a"), node("b", OFFLINE), node("c", OFFLINE)], fills)).toBe(
      "Two of three do not answer.",
    );
    expect(howServersAre([node("a", OFFLINE), node("b", OFFLINE)], [])).toBe(
      "None of them answers.",
    );
  });

  it("looks only at what is about servers", () => {
    const needs = ["/console/servers/a", "/console/servers/ab/work", "/console/moves/a"].map(need);
    expect(aboutServers(needs).map((n) => n.link)).toEqual([
      "/console/servers/a",
      "/console/servers/ab/work",
    ]);
    expect(aboutServers(needs, "ab").map((n) => n.link)).toEqual(["/console/servers/ab/work"]);
    expect(aboutServers(undefined)).toEqual([]);
  });
});

describe("numbers of a server", () => {
  it("are as rough as they are", () => {
    expect([0.4, 1, 9, 20, 200, 4000].map(lastsFor)).toEqual([
      "within a day",
      "in about one day",
      "in about nine days",
      "in about three weeks",
      "in about seven months",
      "not within a year",
    ]);
    expect([
      failedWords(0, 0),
      failedWords(10, 0),
      failedWords(18_000, 20),
      failedWords(10, 7),
    ]).toEqual(["Nobody asked for anything", "None failed", "One in 900 failed", "70% failed"]);
  });

  it("have their unit once if it is the same", () => {
    const GiB = 1024 ** 3;
    expect(ofSize(37 * GiB, 64 * GiB)).toBe("37.0 of 64.0 GiB");
    expect(ofSize(350 * GiB, 1800 * GiB)).toBe("350 GiB of 1.8 TiB");
  });
});
