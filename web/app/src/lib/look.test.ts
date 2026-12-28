// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import { CustomerService, HostingService, LookOverSchema, LookSchema } from "@innkeeper/api";
import { afterEach, describe, expect, it, vi } from "vitest";
import { enterLook, leaveLook, sendLook } from "./look.ts";

afterEach(() => {
  window.sessionStorage.clear();
  vi.unstubAllGlobals();
});

function calls(over = false) {
  const said: (string | null)[] = [];
  const transport = createRouterTransport(
    ({ service }) => {
      service(HostingService, {
        listAccounts: (_, context) => {
          said.push(context.requestHeader.get("Innkeeper-Look"));
          if (over) {
            throw new ConnectError("it is over", Code.FailedPrecondition, undefined, [
              { desc: LookOverSchema, value: {} },
            ]);
          }
          return {};
        },
      });
      service(CustomerService, {
        endLook: (_, context) => {
          said.push(context.requestHeader.get("Innkeeper-Look"));
          return {};
        },
      });
    },
    { transport: { interceptors: [sendLook] } },
  );
  return { said, transport };
}

describe("a look at a customer's panel", () => {
  it("is said with each call but the one that ends it, until one leaves", async () => {
    const { said, transport } = calls();
    const hosting = createClient(HostingService, transport);
    const went: string[] = [];
    await hosting.listAccounts({});
    enterLook(create(LookSchema, { id: "l1" }), "c1", {}, (to) => went.push(to));
    await hosting.listAccounts({});
    await createClient(CustomerService, transport).endLook({ id: "l1" });
    leaveLook((to) => went.push(to));
    await hosting.listAccounts({});
    expect(said).toEqual([null, "l1", null, null]);
    expect(went).toEqual(["/panel", "/console/customers/c1"]);
  });

  it("goes to what it is about, and back to where it began", () => {
    const went: string[] = [];
    const go = (to: string) => went.push(to);
    enterLook(create(LookSchema, { id: "l1" }), "c1", { to: "/panel/x", back: "/console/y" }, go);
    leaveLook(go);
    leaveLook(go);
    expect(went).toEqual(["/panel/x", "/console/y", "/"]);
  });

  it("leaves once it is over", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { assign });
    const { transport } = calls(true);
    enterLook(create(LookSchema, { id: "l1" }), "c1", {}, () => undefined);
    const hosting = createClient(HostingService, transport);
    const both = [hosting.listAccounts({}), hosting.listAccounts({})];
    for (const call of both) await expect(call).rejects.toThrow("it is over");
    expect(assign.mock.calls).toEqual([["/console/customers/c1"]]);
    expect(window.sessionStorage.length).toBe(0);
  });
});
