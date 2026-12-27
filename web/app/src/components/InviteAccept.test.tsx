// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AcceptInvitationResponseSchema,
  AccountService,
  AuthService,
  BeginAcceptInvitationResponseSchema,
  FinishAcceptInvitationResponseSchema,
  GetCurrentUserResponseSchema,
  GetInvitationResponseSchema,
  GetSetupStateResponseSchema,
  InvitationService,
  type InvitedByOrderSchema,
  SetupService,
  UserSchema,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { InviteAccept } from "./InviteAccept.tsx";
import {
  expectAccessible,
  fakeAssertion,
  fakePasskeys,
  fakeRegistration,
  renderWithApi,
} from "./test-utils.tsx";

const creationOptions = JSON.stringify({
  challenge: "AQID",
  rp: { id: "panel.example.com", name: "Innkeeper" },
  user: { id: "BAU", name: "bob@example.com", displayName: "Bob" },
  pubKeyCredParams: [{ type: "public-key", alg: -7 }],
});

function server({
  accountExists = false,
  signedInAs,
  order,
  confirms = false,
  calls = [],
}: {
  accountExists?: boolean;
  signedInAs?: string;
  order?: MessageInitShape<typeof InvitedByOrderSchema>;
  confirms?: boolean;
  calls?: string[];
}) {
  return createRouterTransport(({ service }) => {
    service(InvitationService, {
      getInvitation: (req) => {
        if (req.token !== "good" || calls.includes(`confirm:${req.token}`))
          throw new ConnectError("this invitation link is invalid", Code.NotFound);
        return create(GetInvitationResponseSchema, {
          email: "bob@example.com",
          organizationName: "Host",
          roleName: "Support",
          inviterName: "Ada",
          accountExists,
          order,
          confirms,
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
      beginSignIn: () => ({
        ceremonyId: "c2",
        requestOptionsJson: JSON.stringify({ challenge: "AQID", rpId: "panel.example.com" }),
      }),
      finishSignIn: () => {
        calls.push("sign in");
        return {};
      },
    });
    service(AccountService, {
      confirmAddress: (req) => {
        calls.push(`confirm:${req.token}`);
        return { email: "bob@example.com" };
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
    fireEvent.change(await screen.findByLabelText("Your name"), { target: { value: "Bob" } });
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

  it("lets somebody with an account sign in, who is not", async () => {
    fakePasskeys().get.mockResolvedValue(fakeAssertion());
    const calls: string[] = [];
    const onJoined = vi.fn();
    renderWithApi(
      <InviteAccept token="good" onJoined={onJoined} />,
      server({ accountExists: true, order: { number: "1", language: "de" }, calls }),
    );
    expect(await screen.findByText(/haben Sie schon einen Zugang/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Mit einem Passkey anmelden" }));
    await vi.waitFor(() => expect(onJoined).toHaveBeenCalled());
    expect(calls).toEqual(["sign in", "accept"]);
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

  it("lets whoever ordered in, in their language and with the name that they entered", async () => {
    const credentials = fakePasskeys();
    credentials.create.mockResolvedValue(fakeRegistration());
    const calls: string[] = [];
    const onJoined = vi.fn();
    const order = { number: "B7K2-9QXM", language: "de", host: "Ada Hosting", name: "Bob Beck" };
    const { container } = renderWithApi(
      <InviteAccept token="good" onJoined={onJoined} />,
      server({ order, calls }),
    );
    expect(await screen.findByText(/^Für die Bestellung B7K2-9QXM/)).toBeVisible();
    expect(screen.queryByText(/invited/)).toBeNull();
    expect(await screen.findByLabelText("Ihr Name")).toHaveValue("Bob Beck");
    expect(screen.getByText(/^Ein Passkey ersetzt das Passwort/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Passkey erstellen und hineingehen" }));
    await vi.waitFor(() => expect(onJoined).toHaveBeenCalled());
    expect(calls).toEqual(["begin:Bob Beck", "finish"]);
  });

  it("goes on with an account that says that the address is its own", async () => {
    fakePasskeys();
    const calls: string[] = [];
    renderWithApi(
      <InviteAccept token="good" onJoined={vi.fn()} />,
      server({ signedInAs: "bob@example.com", order: { number: "1", language: "en" }, calls }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Add the order to my account" }));
    await vi.waitFor(() => expect(calls).toEqual(["accept"]));
  });

  it("asks whoever was faster on the page of the order whether the address is theirs", async () => {
    fakePasskeys();
    const calls: string[] = [];
    renderWithApi(
      <InviteAccept token="good" onJoined={vi.fn()} />,
      server({ confirms: true, signedInAs: "bob@example.com", order: { language: "de" }, calls }),
    );
    expect(await screen.findByText(/dass bob@example.com Ihre Adresse ist/)).toBeVisible();
    fireEvent.click(await screen.findByRole("button", { name: "Ja, das ist meine" }));
    expect(await screen.findByText(/^Danke. bob@example.com ist jetzt Ihre/)).toBeVisible();
    expect(calls).toEqual(["confirm:good"]);
  });

  it("has them sign in first, if they are not", async () => {
    fakePasskeys().get.mockResolvedValue(fakeAssertion());
    const calls: string[] = [];
    renderWithApi(
      <InviteAccept token="good" onJoined={vi.fn()} />,
      server({ confirms: true, order: { language: "de" }, calls }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Mit einem Passkey anmelden" }));
    expect(await screen.findByText(/^Danke. bob@example.com ist jetzt Ihre/)).toBeVisible();
    expect(calls).toEqual(["sign in", "confirm:good"]);
  });

  it("explains a bad link", async () => {
    renderWithApi(<InviteAccept token="bad" onJoined={vi.fn()} />, server({}));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "This invitation link is invalid. Ask whoever invited you for a new one. If you ordered something, write to your host.",
    );
  });
});
