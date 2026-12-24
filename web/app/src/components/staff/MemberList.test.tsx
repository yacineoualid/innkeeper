// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AuthService,
  BeginVerificationResponseSchema,
  FinishVerificationResponseSchema,
  ListMembersResponseSchema,
  ListSshKeysResponseSchema,
  type Member,
  MemberSchema,
  RemoveMemberResponseSchema,
  RoleSchema,
  SshKeySchema,
  SshKeyService,
  StepUpRequiredSchema,
  TeamService,
  UpdateMemberRoleResponseSchema,
  UserSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { fakeAssertion, fakePasskeys, renderWithApi } from "../test-utils.tsx";
import { MemberList } from "./MemberList.tsx";

const roles = [
  create(RoleSchema, { id: "owner", name: "Owner" }),
  create(RoleSchema, { id: "support", name: "Support" }),
  create(RoleSchema, { id: "auditor", name: "Auditor" }),
];

const member = (id: string, name: string, role: string) =>
  create(MemberSchema, {
    user: create(UserSchema, { id, name, email: `${id}@example.com` }),
    role,
  });

/** A team service whose first role change asks for a recent passkey. */
function server(calls: string[]) {
  let members: Member[] = [member("ada", "Ada", "owner"), member("grace", "Grace", "support")];
  let verified = false;
  return createRouterTransport(({ service }) => {
    service(TeamService, {
      listMembers: () => create(ListMembersResponseSchema, { members }),
      updateMemberRole: (req) => {
        if (!verified) {
          throw new ConnectError("confirm it is you", Code.PermissionDenied, undefined, [
            { desc: StepUpRequiredSchema, value: {} },
          ]);
        }
        calls.push(req.role);
        members = members.map((m) => (m.user?.id === req.userId ? { ...m, role: req.role } : m));
        return create(UpdateMemberRoleResponseSchema, {});
      },
    });
    service(AuthService, {
      beginVerification: () =>
        create(BeginVerificationResponseSchema, {
          ceremonyId: "v1",
          requestOptionsJson: JSON.stringify({ challenge: "AQID", userVerification: "required" }),
        }),
      finishVerification: () => {
        verified = true;
        return create(FinishVerificationResponseSchema, {});
      },
    });
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("MemberList", () => {
  it("keeps the picked role through a passkey confirmation", async () => {
    const credentials = fakePasskeys();
    credentials.get.mockResolvedValue(fakeAssertion());
    const calls: string[] = [];
    renderWithApi(
      <StepUpProvider>
        <MemberList roles={roles} myId="ada" canManage />
      </StepUpProvider>,
      server(calls),
    );

    const select = await screen.findByLabelText("Role of Grace");
    expect(screen.queryByLabelText("Role of Ada")).not.toBeInTheDocument();
    fireEvent.change(select, { target: { value: "auditor" } });

    const dialog = await screen.findByRole("dialog", { name: "Confirm it is you" });
    expect(select).toHaveValue("auditor");
    fireEvent.click(screen.getByRole("button", { name: "Use passkey" }));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());

    await waitFor(() => expect(calls).toEqual(["auditor"]));
    await waitFor(() => expect(select).toHaveValue("auditor"));
  });

  it("goes back to the saved role when the confirmation is cancelled", async () => {
    fakePasskeys();
    const calls: string[] = [];
    renderWithApi(
      <StepUpProvider>
        <MemberList roles={roles} myId="ada" canManage />
      </StepUpProvider>,
      server(calls),
    );

    const select = await screen.findByLabelText("Role of Grace");
    fireEvent.change(select, { target: { value: "auditor" } });
    await screen.findByRole("dialog", { name: "Confirm it is you" });
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

    await waitFor(() => expect(select).toHaveValue("support"));
    expect(calls).toEqual([]);
  });

  it("lists the SSH keys a person added before removing them", async () => {
    const removed = vi.fn();
    renderWithApi(
      <StepUpProvider>
        <MemberList roles={roles} myId="ada" canManage />
      </StepUpProvider>,
      createRouterTransport(({ service }) => {
        service(TeamService, {
          listMembers: () =>
            create(ListMembersResponseSchema, {
              members: [member("ada", "Ada", "owner"), member("grace", "Grace", "support")],
            }),
          removeMember: (req) => {
            removed(req.userId);
            return create(RemoveMemberResponseSchema, {});
          },
        });
        service(SshKeyService, {
          listSshKeys: (req) =>
            create(ListSshKeysResponseSchema, {
              keys:
                req.addedBy === "grace"
                  ? [
                      create(SshKeySchema, {
                        id: "k1",
                        projectId: "a1",
                        projectName: "alice",
                        name: "laptop",
                      }),
                    ]
                  : [],
            }),
        });
      }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Remove Grace" }));
    const keys = await screen.findByRole("list", { name: "SSH keys they added" });
    expect(keys).toHaveTextContent("alice: laptop");
    expect(screen.getByRole("link", { name: "alice" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/files",
    );
    expect(screen.getByText(/keep working after they go/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove Grace" }));
    await waitFor(() => expect(removed).toHaveBeenCalledWith("grace"));
  });
});
