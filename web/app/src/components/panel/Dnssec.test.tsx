// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type DnssecSchema,
  DnssecState,
  SignZoneResponseSchema,
  UnsignZoneResponseSchema,
  ZoneSchema,
  ZoneService,
  ZoneUse,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { DnssecParts } from "./Dnssec.tsx";

const key = {
  keyTag: 14003,
  algorithm: 13,
  digestType: 2,
  digest: "C252A6B7",
  ds: "14003 13 2 C252A6B7",
  dnskey: "257 3 13 PLHYyjGI W4yhrpU9",
};

async function show(
  dnssec: MessageInitShape<typeof DnssecSchema>,
  says: RegExp,
  { use = ZoneUse.USED, canManage = true, refuse = "" } = {},
) {
  const calls = { on: vi.fn(), off: vi.fn(), change: vi.fn(async () => undefined) };
  renderWithApi(
    <StepUpProvider>
      <DnssecParts
        zone={create(ZoneSchema, { id: "z1", name: "example.com", use, dnssec })}
        canManage={canManage}
        onChange={calls.change}
      />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(ZoneService, {
        signZone: (req) => {
          calls.on(req.zoneId);
          return create(SignZoneResponseSchema);
        },
        unsignZone: (req) => {
          calls.off(req.zoneId);
          if (refuse) throw new ConnectError(refuse, Code.FailedPrecondition);
          return create(UnsignZoneResponseSchema);
        },
      });
    }),
  );
  await screen.findByText(says);
  return calls;
}

const button = (name: string) => screen.queryByRole("button", { name });

describe("DNSSEC", () => {
  it("signs a domain that leads here", async () => {
    const calls = await show({ state: DnssecState.OFF }, /^With signatures/);
    await expectAccessible();
    fireEvent.click(screen.getByRole("button", { name: "Turn DNSSEC on" }));
    await waitFor(() => expect(calls.change).toHaveBeenCalled());
    expect(calls.on).toHaveBeenCalledWith("z1");
  });

  it("asks to let the domain lead here first", async () => {
    await show({ state: DnssecState.OFF }, /^With signatures/, { use: ZoneUse.NOT_YET });
    expect(screen.getByText("First let the domain lead here.")).toBeInTheDocument();
    expect(button("Turn DNSSEC on")).toBeNull();
  });

  it("shows what the registrar has to know", async () => {
    await show({ state: DnssecState.WAITING, ...key }, /^The domain is signed/);
    expect(screen.getByLabelText("Key tag")).toHaveValue("14003");
    expect(screen.getByLabelText("Algorithm")).toHaveValue("13");
    expect(screen.getByLabelText("Digest type")).toHaveValue("2");
    expect(screen.getByLabelText("Digest")).toHaveValue("C252A6B7");
    fireEvent.click(screen.getByText("The registrar asks for something else"));
    expect(screen.getByLabelText("DS record")).toHaveValue("14003 13 2 C252A6B7");
    expect(screen.getByLabelText("Public key")).toHaveValue("PLHYyjGIW4yhrpU9");
    await expectAccessible();
  });

  it("begins at the registrar to turn it off", async () => {
    const calls = await show(
      { state: DnssecState.PROTECTED, ...key },
      /^The registry knows the key/,
      { refuse: "the registry did not answer" },
    );
    expect(screen.queryByLabelText("Digest")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Turn DNSSEC off" }));
    expect(await screen.findByText(/registry did not answer/i)).toBeInTheDocument();
    expect(calls.off).toHaveBeenCalledWith("z1");
  });

  it("waits until it is safe, and can be kept on", async () => {
    const calls = await show(
      { state: DnssecState.LEAVING, ...key, registry: [key.ds] },
      /^Have the DS/,
    );
    expect(screen.getByText("Have the DS record removed at the registrar.")).toBeInTheDocument();
    expect(screen.getByText(key.ds)).toBeInTheDocument();
    expect(button("Turn DNSSEC off")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Keep DNSSEC on" }));
    await waitFor(() => expect(calls.on).toHaveBeenCalled());
  });

  it("says when the signatures go", async () => {
    await show(
      {
        state: DnssecState.LEAVING,
        ...key,
        safeAt: timestampFromDate(new Date("2026-12-27T10:00:00Z")),
      },
      /^The registry has forgotten/,
    );
    expect(screen.getByText(/The registry has forgotten the key/)).toHaveTextContent("2026");
  });

  it.each([
    [key, ZoneUse.USED, /Enter this at the registrar, in place of what is there/, 1],
    [{}, ZoneUse.USED, /says that it is signed, and here it is not/, 0],
    [{}, ZoneUse.NOT_YET, /wait for two days, before you let the domain lead here/, 0],
  ])("warns of a key that does not fit: %j, use %s", async (own, use, text, fields) => {
    await show({ state: DnssecState.WRONG, ...own, registry: ["4711 13 2 ABAB"] }, text, { use });
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.getByText("4711 13 2 ABAB")).toBeInTheDocument();
    expect(screen.queryAllByLabelText("Digest")).toHaveLength(fields);
    await expectAccessible();
  });

  it("shows readers no buttons", async () => {
    await show({ state: DnssecState.PROTECTED, ...key }, /^The registry knows/, {
      canManage: false,
    });
    expect(button("Turn DNSSEC off")).toBeNull();
  });
});
