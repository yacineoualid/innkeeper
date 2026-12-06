// SPDX-License-Identifier: Apache-2.0

import { create } from "@bufbuild/protobuf";
import { createClient, createRouterTransport } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { GetVersionResponseSchema, SystemService } from "./index.ts";

describe("SystemService client", () => {
  it("calls GetVersion through a transport", async () => {
    const transport = createRouterTransport(({ service }) => {
      service(SystemService, {
        getVersion: () =>
          create(GetVersionResponseSchema, { version: "1.2.3", platform: "linux/amd64" }),
      });
    });
    const res = await createClient(SystemService, transport).getVersion({});
    expect(res.version).toBe("1.2.3");
    expect(res.platform).toBe("linux/amd64");
  });
});
