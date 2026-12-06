// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type BeginCreateFirstAdminRequest,
  BeginCreateFirstAdminResponseSchema,
  type FinishCreateFirstAdminRequest,
  FinishCreateFirstAdminResponseSchema,
  GetSetupStateResponseSchema,
  SetupService,
  SystemService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SetupForm } from "./SetupForm.tsx";
import { fakePasskeys, fakeRegistration, renderWithApi } from "./test-utils.tsx";

const options = JSON.stringify({
  challenge: "AQID",
  rp: { id: "panel.example.com", name: "Innkeeper" },
  user: { id: "BAUG", name: "ada@example.com", displayName: "Ada Lovelace" },
  pubKeyCredParams: [{ type: "public-key", alg: -7 }],
});

function server(needsFirstAdmin: boolean, begin = vi.fn(), finish = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(SystemService, {});
    service(SetupService, {
      getSetupState: () => create(GetSetupStateResponseSchema, { needsFirstAdmin }),
      beginCreateFirstAdmin: (req) => {
        begin(req);
        return create(BeginCreateFirstAdminResponseSchema, {
          ceremonyId: "c1",
          creationOptionsJson: options,
        });
      },
      finishCreateFirstAdmin: (req) => {
        finish(req);
        return create(FinishCreateFirstAdminResponseSchema, {});
      },
    });
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SetupForm", () => {
  it("creates the first administrator with a passkey", async () => {
    const credentials = fakePasskeys();
    credentials.create.mockResolvedValue(fakeRegistration());
    const begin = vi.fn();
    const finish = vi.fn();
    const onCreated = vi.fn();
    renderWithApi(<SetupForm token="t0k3n" onCreated={onCreated} />, server(true, begin, finish));

    fireEvent.change(await screen.findByLabelText("Your name"), {
      target: { value: "Ada Lovelace" },
    });
    fireEvent.change(screen.getByLabelText("Email address"), {
      target: { value: "ada@example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create passkey and continue" }));

    await waitFor(() => expect(onCreated).toHaveBeenCalledOnce());
    const sent = begin.mock.calls[0]?.[0] as BeginCreateFirstAdminRequest;
    expect([sent.setupToken, sent.name, sent.email]).toEqual([
      "t0k3n",
      "Ada Lovelace",
      "ada@example.com",
    ]);
    const publicKey = credentials.create.mock.calls[0]?.[0]
      .publicKey as PublicKeyCredentialCreationOptions;
    expect(new Uint8Array(publicKey.user.id as ArrayBuffer)).toEqual(new Uint8Array([4, 5, 6]));
    const done = finish.mock.calls[0]?.[0] as FinishCreateFirstAdminRequest;
    expect(done.ceremonyId).toBe("c1");
    expect(JSON.parse(done.credentialJson).response.attestationObject).toBe("BA");
  });

  it("explains how to get a setup link", async () => {
    fakePasskeys();
    renderWithApi(<SetupForm token="" onCreated={vi.fn()} />, server(true));
    expect(
      await screen.findByText("sudo -u innkeeper innkeeper-core setup-url"),
    ).toBeInTheDocument();
  });

  it("sends people to sign-in once set up", async () => {
    fakePasskeys();
    renderWithApi(<SetupForm token="t0k3n" onCreated={vi.fn()} />, server(false));
    expect(
      await screen.findByText("This installation already has an administrator."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to sign-in" })).toHaveAttribute("href", "/sign-in");
  });
});
