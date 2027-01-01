// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AuthService,
  type Invitation,
  InvitationSchema,
  type Member,
  MemberSchema,
  SshKeyService,
  StepUpRequiredSchema,
  TeamService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, fakeAssertion, fakePasskeys, renderWithApi } from "../test-utils.tsx";
import { Staff } from "./Staff.tsx";

const roles = [
  { id: "owner", name: "Owner", description: "Full control." },
  { id: "support", name: "Support", description: "Answers customers." },
  { id: "auditor", name: "Auditor", description: "Reads the log." },
];
const member = (id: string, name: string, role: string) =>
  create(MemberSchema, { user: { id, name, email: `${id}@example.com` }, role });

/** A made-up team. Its changes ask for a recent passkey, if that is wanted. */
function show({ canManage = true, asks = false } = {}) {
  const calls: unknown[] = [];
  let members: Member[] = [member("ada", "Ada", "owner"), member("grace", "Grace", "support")];
  let invitations: Invitation[] = [];
  let verified = !asks;
  const told = (what: unknown) => {
    if (!verified)
      throw new ConnectError("confirm it is you", Code.PermissionDenied, undefined, [
        { desc: StepUpRequiredSchema, value: {} },
      ]);
    calls.push(what);
  };
  const view = renderWithApi(
    <StepUpProvider>
      <Staff myId="ada" canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(TeamService, {
        listRoles: () => ({ roles }),
        listMembers: () => ({ members }),
        listInvitations: () => ({ invitations }),
        createInvitation: (r) => {
          told(["invite", r.email, r.role]);
          const invitation = create(InvitationSchema, { id: "i1", email: r.email, role: r.role });
          invitations = [invitation];
          return { invitation, url: "https://panel.example.com/invite#token=abc" };
        },
        revokeInvitation: (r) => {
          told(["revoke", r.id]);
          invitations = [];
          return {};
        },
        updateMemberRole: (r) => {
          told(["role", r.userId, r.role]);
          members = members.map((m) => (m.user?.id === r.userId ? { ...m, role: r.role } : m));
          return {};
        },
        removeMember: (r) => {
          told(["remove", r.userId]);
          members = members.filter((m) => m.user?.id !== r.userId);
          return {};
        },
      });
      service(AuthService, {
        beginVerification: () => ({
          ceremonyId: "v1",
          requestOptionsJson: JSON.stringify({ challenge: "AQID", userVerification: "required" }),
        }),
        finishVerification: () => {
          verified = true;
          return {};
        },
      });
      service(SshKeyService, {
        listSshKeys: (r) => ({
          keys:
            r.addedBy === "grace"
              ? [{ id: "k1", projectId: "a1", projectName: "alice", name: "laptop" }]
              : [],
        }),
      });
    }),
  );
  return { calls, ...view };
}

const click = async (name: string) => fireEvent.click(await screen.findByRole("button", { name }));
const rows = async () =>
  within(await screen.findByRole("list", { name: "Staff" })).getAllByRole("listitem");

afterEach(() => vi.unstubAllGlobals());

describe("Staff", () => {
  it("says who works here and what the roles are for", async () => {
    const { container } = show({ canManage: false });
    expect((await rows()).map((r) => r.textContent)).toEqual([
      expect.stringMatching(/Adaada@example.comOwner That is youYour account$/),
      expect.stringMatching(/Gracegrace@example.comSupport/),
    ]);
    expect(screen.getByText("Answers customers.")).toBeVisible();
    // Whoever only reads changes nothing.
    expect(screen.queryByRole("button")).toBeNull();
    await expectAccessible(container);
  });

  it("lets somebody in, shows the link once, and takes it back", async () => {
    const { calls } = show();
    await click("Let somebody in…");
    const form = within(await screen.findByRole("form", { name: "Let somebody in" }));
    fireEvent.change(form.getByLabelText("Their email address"), {
      target: { value: "bob@example.com" },
    });
    fireEvent.click(form.getByRole("radio", { name: /^Owner/ }));
    await expectAccessible();
    await click("Make the link");
    expect(await screen.findByLabelText("Invitation link")).toHaveValue(
      "https://panel.example.com/invite#token=abc",
    );
    await click("Done");
    await waitFor(async () => expect(await rows()).toHaveLength(3));
    await click("Take back the invitation for bob@example.com");
    await waitFor(async () => expect(await rows()).toHaveLength(2));
    expect(calls).toEqual([
      ["invite", "bob@example.com", "owner"],
      ["revoke", "i1"],
    ]);
  });

  it("keeps the chosen role through a passkey confirmation", async () => {
    fakePasskeys().get.mockResolvedValue(fakeAssertion());
    const { calls } = show({ asks: true });
    await click("Change… Grace");
    fireEvent.click(await screen.findByRole("radio", { name: /^Auditor/ }));
    await click("Save");
    await screen.findByRole("dialog", { name: "Confirm it is you" });
    await click("Use passkey");
    expect(await screen.findByText("Saved.")).toBeVisible();
    expect(screen.getByRole("radio", { name: /^Auditor/ })).toBeChecked();
    expect(calls).toEqual([["role", "grace", "auditor"]]);
  });

  it("changes nothing if the confirmation is cancelled", async () => {
    fakePasskeys();
    const { calls } = show({ asks: true });
    await click("Change… Grace");
    fireEvent.click(await screen.findByRole("radio", { name: /^Auditor/ }));
    await click("Save");
    const asks = within(await screen.findByRole("dialog", { name: "Confirm it is you" }));
    fireEvent.click(asks.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toBeEnabled());
    expect(screen.queryByText("Saved.")).toBeNull();
    expect(calls).toEqual([]);
  });

  it("lists the SSH keys a person added before removing them", async () => {
    const { calls } = show();
    await click("Change… Grace");
    fireEvent.click(await screen.findByText("They do not work here any more"));
    const keys = await screen.findByRole("list", { name: "SSH keys they added" });
    expect(keys).toHaveTextContent("alice: laptop");
    expect(screen.getByRole("link", { name: "alice" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/files",
    );
    expect(screen.getByText(/keep working after they go/)).toBeVisible();
    await expectAccessible();
    await click("Remove Grace");
    await waitFor(async () => expect(await rows()).toHaveLength(1));
    expect(calls).toEqual([["remove", "grace"]]);
  });
});
