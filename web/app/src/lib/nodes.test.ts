// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { NodeFactsSchema, NodeRole, NodeSchema, NodeStatus } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  describeStatus,
  describeSystem,
  formatBytes,
  joinCommand,
  nodeRoles,
  refreshInterval,
  roleName,
} from "./nodes.ts";

describe("nodes", () => {
  it("names every role once", () => {
    const roles = Object.values(NodeRole).filter(
      (r): r is NodeRole => typeof r === "number" && r !== NodeRole.UNSPECIFIED,
    );
    expect(nodeRoles.map((r) => r.role).sort()).toEqual(roles.sort());
    expect(roleName(NodeRole.MAIL_STORE)).toBe("Mailboxes");
    expect(roleName(99 as NodeRole)).toBe("Unknown role");
  });

  it("describes statuses", () => {
    expect(describeStatus(NodeStatus.ONLINE)).toEqual({ label: "Online", tone: "success" });
    expect(describeStatus(NodeStatus.OFFLINE).tone).toBe("danger");
    expect(describeStatus(99 as NodeStatus).label).toBe("Unknown");
  });

  it("formats sizes", () => {
    expect(formatBytes(0n)).toBe("0 B");
    expect(formatBytes(1536n)).toBe("1.5 KiB");
    expect(formatBytes(8_169_000_000n)).toBe("7.6 GiB");
    expect(formatBytes(512n * 1024n ** 3n)).toBe("512 GiB");
  });

  it("describes a server's system", () => {
    const node = create(NodeSchema, {
      facts: create(NodeFactsSchema, {
        osName: "Debian GNU/Linux 13 (trixie)",
        kernel: "6.12.38",
        arch: "amd64",
        cpus: 1,
        memoryBytes: 2n * 1024n ** 3n,
      }),
    });
    expect(describeSystem(node)).toBe(
      "Debian GNU/Linux 13 (trixie) · Linux 6.12.38 · amd64 · 1 CPU · 2.0 GiB",
    );
    const bare = create(NodeSchema, {
      facts: create(NodeFactsSchema, { osId: "debian", osVersion: "13" }),
    });
    expect(describeSystem(bare)).toBe("debian 13");
    expect(describeSystem(create(NodeSchema, {}))).toBe("");
  });

  it("refreshes faster while a join token is open", () => {
    expect(refreshInterval(0)).toBe(15_000);
    expect(refreshInterval(2)).toBe(5_000);
  });

  it("builds the join command", () => {
    expect(joinCommand("ikjoin_abc")).toBe("sudo innkeeperd join ikjoin_abc");
  });
});
