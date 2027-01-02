// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { EdgeCertificateSchema, NodeRole, NodeStatus } from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  addCommand,
  certificateExpiry,
  describeStatus,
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
    expect(describeStatus(NodeStatus.ONLINE)).toEqual({ label: "There", tone: "success" });
    expect(describeStatus(NodeStatus.OFFLINE).tone).toBe("danger");
    expect(describeStatus(99 as NodeStatus).label).toBe("Unknown");
  });

  it("formats sizes", () => {
    expect(formatBytes(0n)).toBe("0 B");
    expect(formatBytes(1536n)).toBe("1.5 KiB");
    expect(formatBytes(8_169_000_000n)).toBe("7.6 GiB");
    expect(formatBytes(512n * 1024n ** 3n)).toBe("512 GiB");
  });

  it("refreshes faster while a join token is open", () => {
    expect(refreshInterval(0)).toBe(15_000);
    expect(refreshInterval(2)).toBe(5_000);
  });

  it("builds the command that joins a server", () => {
    expect(joinCommand("ikjoin_abc")).toBe("sudo innkeeperd join ikjoin_abc");
    const installer = "https://github.com/yacineoualid/innkeeper/releases/download";
    expect(addCommand("ikjoin_abc", "v0.4.0-rc.2")).toBe(
      `curl -fsSLO ${installer}/v0.4.0-rc.2/install.sh && sudo bash install.sh --join ikjoin_abc`,
    );
    // Nobody gave out these, so there is nothing to load.
    for (const own of ["", "dev", "0.4.0-3-gabc", "v0.4.0+dirty"]) {
      expect(addCommand("ikjoin_abc", own)).toBe("sudo innkeeperd join ikjoin_abc");
    }
  });

  it("flags certificates that expire soon", () => {
    const now = new Date("2026-12-18T12:00:00Z");
    const until = (iso: string) =>
      create(EdgeCertificateSchema, { notAfter: timestampFromDate(new Date(iso)) });
    expect(certificateExpiry(until("2027-03-01T00:00:00Z"), now)).toBeUndefined();
    expect(certificateExpiry(until("2026-12-25T00:00:00Z"), now)?.label).toBe("Expires soon");
    expect(certificateExpiry(until("2026-12-01T00:00:00Z"), now)?.label).toBe("Expired");
    expect(certificateExpiry(create(EdgeCertificateSchema, {}), now)).toBeUndefined();
  });
});
