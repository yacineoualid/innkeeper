// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AuthService,
  BeginSignInResponseSchema,
  type FinishSignInRequest,
  FinishSignInResponseSchema,
  GetSetupStateResponseSchema,
  SetupService,
  SystemService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SignInForm } from "./SignInForm.tsx";
import { fakeAssertion, fakePasskeys, renderWithApi } from "./test-utils.tsx";

const options = JSON.stringify({
  challenge: "AQID",
  rpId: "panel.example.com",
  userVerification: "required",
});

function server({
  needsFirstAdmin = false,
  finish,
}: {
  needsFirstAdmin?: boolean;
  finish?: (req: FinishSignInRequest) => void;
}) {
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      getSetupState: () => create(GetSetupStateResponseSchema, { needsFirstAdmin }),
    });
    service(SystemService, {});
    service(AuthService, {
      beginSignIn: () =>
        create(BeginSignInResponseSchema, { ceremonyId: "c1", requestOptionsJson: options }),
      finishSignIn: (req) => {
        finish?.(req);
        return create(FinishSignInResponseSchema, {});
      },
    });
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SignInForm", () => {
  it("signs in with a passkey", async () => {
    const credentials = fakePasskeys();
    credentials.get.mockResolvedValue(fakeAssertion());
    const finish = vi.fn();
    const onSignedIn = vi.fn();
    renderWithApi(<SignInForm onSignedIn={onSignedIn} />, server({ finish }));

    fireEvent.click(await screen.findByRole("button", { name: "Sign in with your passkey" }));

    await waitFor(() => expect(onSignedIn).toHaveBeenCalledOnce());
    const options = credentials.get.mock.calls[0]?.[0]
      .publicKey as PublicKeyCredentialRequestOptions;
    expect(new Uint8Array(options.challenge as ArrayBuffer)).toEqual(new Uint8Array([1, 2, 3]));
    const req = finish.mock.calls[0]?.[0] as FinishSignInRequest;
    expect(req.ceremonyId).toBe("c1");
    expect(JSON.parse(req.credentialJson).response.userHandle).toBe("Bg");
  });

  it("explains a cancelled passkey prompt", async () => {
    fakePasskeys().get.mockRejectedValue(new DOMException("cancelled", "NotAllowedError"));
    const onSignedIn = vi.fn();
    renderWithApi(<SignInForm onSignedIn={onSignedIn} />, server({}));

    fireEvent.click(await screen.findByRole("button", { name: "Sign in with your passkey" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/cancelled or timed out/);
    expect(onSignedIn).not.toHaveBeenCalled();
  });

  it("shows why the server refused the passkey", async () => {
    fakePasskeys().get.mockResolvedValue(fakeAssertion());
    const finish = () => {
      throw new ConnectError("this passkey was not accepted", Code.Unauthenticated);
    };
    renderWithApi(<SignInForm onSignedIn={vi.fn()} />, server({ finish }));

    fireEvent.click(await screen.findByRole("button", { name: "Sign in with your passkey" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("This passkey was not accepted.");
  });

  it("points to setup while there is no administrator", async () => {
    fakePasskeys();
    renderWithApi(<SignInForm onSignedIn={vi.fn()} />, server({ needsFirstAdmin: true }));
    expect(await screen.findByText(/no administrator yet/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "How to get one" })).toHaveAttribute("href", "/setup");
  });

  it("warns when the browser cannot use passkeys", async () => {
    fakePasskeys(false);
    renderWithApi(<SignInForm onSignedIn={vi.fn()} />, server({}));
    expect(await screen.findByText(/cannot use passkeys/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in with your passkey" })).toBeDisabled();
  });
});
