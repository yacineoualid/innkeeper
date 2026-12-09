// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AcceptInvitationResponseSchema,
  AuthService,
  BeginAcceptInvitationResponseSchema,
  FinishAcceptInvitationResponseSchema,
  GetCurrentUserResponseSchema,
  GetInvitationResponseSchema,
  GetSetupStateResponseSchema,
  InvitationService,
  SetupService,
  UserSchema,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { InviteAccept } from "./InviteAccept.tsx";
import { fakePasskeys, fakeRegistration, renderWithApi } from "./test-utils.tsx";

const creationOptions = JSON.stringify({
  challenge: "AQID",
  rp: { id: "panel.example.com", name: "Innkeeper" },
  user: { id: "BAU", name: "bob@example.com", displayName: "Bob" },
  pubKeyCredParams: [{ type: "public-key", alg: -7 }],
});

function server({
  accountExists = false,
  signedInAs,
  calls = [],
}: {
  accountExists?: boolean;
  signedInAs?: string;
  calls?: string[];
}) {
  return createRouterTransport(({ service }) => {
    service(InvitationService, {
      getInvitation: (req) => {
        if (req.token !== "good")
          throw new ConnectError("this invitation link is invalid", Code.NotFound);
        return create(GetInvitationResponseSchema, {
          email: "bob@example.com",
          organizationName: "Host",
          roleName: "Support",
          inviterName: "Ada",
          accountExists,
        });
      },
      beginAcceptInvitation: (req) => {
        calls.push(`begin:${req.name}`);
        return create(BeginAcceptInvitationResponseSchema, {
          ceremonyId: "c1",
          creationOptionsJson: creationOptions,
        });
      },
      finishAcceptInvitation: () => {
        calls.push("finish");
        return create(FinishAcceptInvitationResponseSchema, {});
      },
      acceptInvitation: () => {
        calls.push("accept");
        return create(AcceptInvitationResponseSchema, {});
      },
    });
    service(AuthService, {
      getCurrentUser: () => {
        if (!signedInAs) throw new ConnectError("sign in to continue", Code.Unauthenticated);
        return create(GetCurrentUserResponseSchema, {
          user: create(UserSchema, { email: signedInAs, name: "Someone" }),
        });
      },
    });
    service(SetupService, {
      getSetupState: () => create(GetSetupStateResponseSchema, { needsFirstAdmin: false }),
    });
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("InviteAccept", () => {
  it("creates an account with a passkey", async () => {
    const credentials = fakePasskeys();
    credentials.create.mockResolvedValue(fakeRegistration());
    const calls: string[] = [];
    const onJoined = vi.fn();
    renderWithApi(<InviteAccept token="good" onJoined={onJoined} />, server({ calls }));

    expect(await screen.findByText(/invited/)).toHaveTextContent(
      "Ada invited bob@example.com to join the staff as Support.",
    );
    fireEvent.change(screen.getByLabelText("Your name"), { target: { value: "Bob" } });
    fireEvent.click(screen.getByRole("button", { name: "Create passkey and join" }));
    await vi.waitFor(() => expect(onJoined).toHaveBeenCalled());
    expect(calls).toEqual(["begin:Bob", "finish"]);
  });

  it("lets the invited account accept when it is signed in", async () => {
    fakePasskeys();
    const calls: string[] = [];
    const onJoined = vi.fn();
    renderWithApi(
      <InviteAccept token="good" onJoined={onJoined} />,
      server({ accountExists: true, signedInAs: "Bob@example.com", calls }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Accept the invitation" }));
    await vi.waitFor(() => expect(onJoined).toHaveBeenCalled());
    expect(calls).toEqual(["accept"]);
  });

  it("asks another signed-in account to sign in as the invited one", async () => {
    fakePasskeys();
    renderWithApi(
      <InviteAccept token="good" onJoined={vi.fn()} />,
      server({ accountExists: true, signedInAs: "eve@example.com" }),
    );
    expect(await screen.findByText(/You are signed in as eve@example.com/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in with a passkey" })).toBeInTheDocument();
  });

  it("explains a bad link", async () => {
    renderWithApi(<InviteAccept token="bad" onJoined={vi.fn()} />, server({}));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "This invitation link is invalid. Ask the person who invited you for a new invitation.",
    );
  });
});
