// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type CreateFtpAccountRequest,
  CreateFtpAccountResponseSchema,
  type EndFtpConnectionRequest,
  type FtpAccount,
  FtpAccountSchema,
  type FtpConnection,
  FtpConnectionSchema,
  FtpDoing,
  FtpService,
  ListFtpAccountsResponseSchema,
  ListFtpConnectionsResponseSchema,
  ListSitesResponseSchema,
  type SetFtpPasswordRequest,
  SetFtpPasswordResponseSchema,
  SiteService,
  type UpdateFtpAccountRequest,
  UpdateFtpAccountResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { FtpAccounts } from "./FtpAccounts.tsx";

const at = timestampFromDate(new Date("2026-12-20T10:00:00Z"));
const designer = create(FtpAccountSchema, {
  id: "f1",
  projectId: "a1",
  login: "designer@bakery",
  folder: "sites/blog/public",
  readOnly: true,
  hasPassword: true,
  createdAt: at,
  lastUsed: "2026-12-24",
});

function show({
  answer = {},
  connections = [],
  canManage = true,
  me,
  nodeId = "n1",
}: {
  answer?: { on?: boolean; most?: number; problem?: string; accounts?: FtpAccount[] };
  connections?: FtpConnection[];
  canManage?: boolean;
  me?: Parameters<typeof signedIn>[1];
  nodeId?: string;
} = {}) {
  const calls = {
    create: [] as CreateFtpAccountRequest[],
    update: [] as UpdateFtpAccountRequest[],
    password: [] as SetFtpPasswordRequest[],
    remove: [] as string[],
    end: [] as EndFtpConnectionRequest[],
  };
  let accounts = answer.accounts ?? [designer];
  let connected = connections;
  const view = renderWithApi(
    <StepUpProvider>
      <FtpAccounts projectId="a1" projectName="bakery" nodeId={nodeId} canManage={canManage} />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, me);
      service(SiteService, {
        listSites: () =>
          create(ListSitesResponseSchema, {
            sites: [{ name: "blog" }, { name: "shop", folder: "public_html" }],
          }),
      });
      service(FtpService, {
        listFtpAccounts: () =>
          create(ListFtpAccountsResponseSchema, {
            on: true,
            most: 50,
            watchedSince: "2026-12-01",
            connection: { host: "host1.example.net", port: 21, implicitPort: 990 },
            ...answer,
            accounts,
          }),
        createFtpAccount: (r) => {
          calls.create.push(r);
          if (r.name === "taken") {
            throw new ConnectError(
              "the project has an account taken@bakery already",
              Code.AlreadyExists,
            );
          }
          const account = create(FtpAccountSchema, {
            id: "f2",
            projectId: "a1",
            login: `${r.name}@bakery`,
            folder: r.folder,
            hasPassword: true,
            createdAt: at,
          });
          accounts = [...accounts, account];
          return create(CreateFtpAccountResponseSchema, {
            account,
            password: r.password ? "" : "made-for-you-1",
          });
        },
        updateFtpAccount: (r) => {
          calls.update.push(r);
          const account = create(FtpAccountSchema, {
            ...designer,
            folder: r.folder,
            readOnly: r.readOnly,
          });
          accounts = [account];
          return create(UpdateFtpAccountResponseSchema, { account });
        },
        setFtpPassword: (r) => {
          calls.password.push(r);
          return create(SetFtpPasswordResponseSchema, {
            account: designer,
            password: r.password ? "" : "made-for-you-2",
          });
        },
        removeFtpAccount: (r) => {
          calls.remove.push(r.id);
          accounts = [];
          return {};
        },
        listFtpConnections: () =>
          create(ListFtpConnectionsResponseSchema, { connections: connected }),
        endFtpConnection: (r) => {
          calls.end.push(r);
          connected = connected.filter((c) => c.id !== r.connectionId);
          return {};
        },
      });
    }),
  );
  return { calls, ...view };
}

describe("FtpAccounts", () => {
  it("shows the accounts and how to connect, and no buttons to readers", async () => {
    show({ canManage: false });
    const list = await screen.findByRole("list", { name: "FTP accounts" });
    expect(within(list).getByRole("heading", { name: "designer@bakery" })).toBeVisible();
    expect(within(list).getByText("Read-only")).toBeVisible();
    expect(list).toHaveTextContent(/Sees sites\/blog\/public, last used on/);
    expect(screen.getByText("host1.example.net")).toBeVisible();
    expect(screen.getByText(/port 21, with encryption/)).toBeVisible();
    expect(await screen.findByText("Nobody is connected.")).toBeVisible();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    await expectAccessible();
  });

  it("makes an account for the folder of a site, and shows its password once", async () => {
    const { calls } = show({ answer: { accounts: [] } });
    expect(await screen.findByText(/No accounts yet/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Let another program in" }));
    const form = screen.getByRole("form", { name: "New FTP account" });
    fireEvent.click(within(form).getByRole("button", { name: "Create the account" }));
    expect(await within(form).findByText(/Enter a name/)).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "a b" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create the account" }));
    expect(await within(form).findByText(/Use up to 32 letters/)).toBeVisible();
    // Whoever types the whole login means the same.
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Shop@bakery" } });
    await within(form).findByRole("option", { name: "The site blog (sites/blog/public)" });
    fireEvent.change(within(form).getByLabelText("What it sees"), {
      target: { value: "public_html" },
    });
    await expectAccessible();
    fireEvent.click(within(form).getByRole("button", { name: "Create the account" }));
    expect(await screen.findByLabelText("Password")).toHaveValue("made-for-you-1");
    expect(screen.getByLabelText("User name")).toHaveValue("shop@bakery");
    expect(screen.getByLabelText("Server")).toHaveValue("host1.example.net");
    expect(calls.create).toHaveLength(1);
    expect(calls.create[0]).toMatchObject({
      projectId: "a1",
      name: "shop",
      folder: "public_html",
      readOnly: false,
      password: "",
    });
    await waitFor(() => expect(form).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
  });

  it("takes a folder that is typed, and a password of one's own", async () => {
    const { calls } = show();
    fireEvent.click(await screen.findByRole("button", { name: "Let another program in" }));
    const form = screen.getByRole("form", { name: "New FTP account" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "taken" } });
    fireEvent.change(within(form).getByLabelText("What it sees"), { target: { value: "" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create the account" }));
    expect(await within(form).findByText(/Enter the folder/)).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Folder"), {
      target: { value: " uploads/camera " },
    });
    fireEvent.click(within(form).getByLabelText("Only read"));
    fireEvent.click(within(form).getByLabelText("Type a password of your own"));
    fireEvent.click(within(form).getByRole("button", { name: "Create the account" }));
    expect(await within(form).findByText(/Enter the password/)).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Password"), {
      target: { value: "a-gate-in-the-rain" },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Create the account" }));
    expect(await within(form).findByText(/has an account taken@bakery already/i)).toBeVisible();
    expect(calls.create[0]).toMatchObject({
      folder: "uploads/camera",
      readOnly: true,
      password: "a-gate-in-the-rain",
    });
  });

  it("changes the folder and the password, and removes an account", async () => {
    const { calls } = show();
    fireEvent.click(await screen.findByRole("button", { name: "Change designer@bakery" }));
    const side = within(await screen.findByRole("dialog", { name: "designer@bakery" }));
    await expectAccessible();
    fireEvent.click(side.getByRole("button", { name: /^What it sees/ }));
    let form = screen.getByRole("form", { name: "What designer@bakery sees" });
    // The site's folder is chosen once the sites are there.
    await waitFor(() =>
      expect(within(form).getByLabelText("What it sees")).toHaveValue("sites/blog/public"),
    );
    fireEvent.change(within(form).getByLabelText("What it sees"), { target: { value: "/" } });
    fireEvent.click(within(form).getByLabelText("Only read"));
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await side.findByText(/Sees all files of the project/)).toBeVisible();
    expect(calls.update[0]).toMatchObject({ id: "f1", folder: "", readOnly: false });

    fireEvent.click(side.getByRole("button", { name: /^A new password/ }));
    form = screen.getByRole("form", { name: "New password for designer@bakery" });
    expect(within(form).getByText(/no longer lets anybody in/)).toBeVisible();
    fireEvent.click(within(form).getByRole("button", { name: "Set a new password" }));
    expect(await side.findByLabelText("Password")).toHaveValue("made-for-you-2");

    fireEvent.click(side.getByRole("button", { name: /^Remove it/ }));
    fireEvent.click(screen.getByRole("button", { name: "Remove the account" }));
    expect(await screen.findByText(/No accounts yet/)).toBeVisible();
    expect(calls.remove).toEqual(["f1"]);
  });

  it("shows a folder that belongs to no site as it is", async () => {
    show({
      answer: { accounts: [create(FtpAccountSchema, { ...designer, folder: "old/place" })] },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Change designer@bakery" }));
    fireEvent.click(await screen.findByRole("button", { name: /^What it sees/ }));
    expect(await screen.findByLabelText("Folder")).toHaveValue("old/place");
  });

  it("shows who is connected, and ends a connection", async () => {
    const { calls } = show({
      connections: [
        create(FtpConnectionSchema, {
          id: "c1",
          ftpAccountId: "f1",
          address: "192.0.2.7",
          since: at,
          doing: FtpDoing.UPLOADS,
          file: "/photos.zip",
          bytes: 5n << 20n,
        }),
        create(FtpConnectionSchema, {
          id: "c2",
          ftpAccountId: "gone",
          address: "192.0.2.8",
          since: at,
        }),
      ],
    });
    const list = await screen.findByRole("list", { name: "FTP connections" });
    expect(list).toHaveTextContent(/designer@bakery from 192\.0\.2\.7Uploads \/photos\.zip, 5/);
    expect(list).toHaveTextContent(/An account that was removed from 192\.0\.2\.8Waits/);
    await expectAccessible();
    fireEvent.click(
      within(list).getByRole("button", {
        name: "End the connection of designer@bakery from 192.0.2.7",
      }),
    );
    await waitFor(() => expect(list).not.toHaveTextContent("192.0.2.7"));
    expect(calls.end[0]).toMatchObject({ projectId: "a1", connectionId: "c1" });
  });

  it("says why an account lets nobody in", async () => {
    show({
      answer: {
        accounts: [
          create(FtpAccountSchema, {
            ...designer,
            hasPassword: false,
            lastUsed: "",
            createdAt: timestampFromDate(new Date("2026-11-01T00:00:00Z")),
            problem: "It has no password yet.",
          }),
        ],
        problem: "Port 21 is taken.",
      },
    });
    expect(await screen.findByText("It has no password yet.")).toBeVisible();
    expect(screen.getByText("Off")).toBeVisible();
    expect(screen.getByText("Port 21 is taken.")).toBeVisible();
    expect(screen.getByText(/not used since/)).toBeVisible();
  });

  it("leads the staff to the switch, and is not there for customers while it is off", async () => {
    const staff = show({
      answer: { on: false, accounts: [] },
      me: { role: "owner", permissions: ["nodes.manage"] },
    });
    expect(await screen.findByRole("link", { name: "Turn it on" })).toHaveAttribute(
      "href",
      "/console/servers/n1/work",
    );
    expect(
      screen.queryByRole("button", { name: "Let another program in" }),
    ).not.toBeInTheDocument();
    staff.unmount();
    const customer = { customers: [{ name: "Bakery" }] };
    const without = show({ answer: { on: false, accounts: [] }, me: customer, nodeId: "" });
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText(/FTP/)).not.toBeInTheDocument();
    without.unmount();
    // With accounts, such as from a move, they hear why these do not work.
    show({ answer: { on: false }, me: customer, nodeId: "" });
    expect(await screen.findByText(/nobody can use these accounts/)).toHaveTextContent(
      /Your host can turn it on/,
    );
  });

  it("has room for so many and no more", async () => {
    show({ answer: { most: 1 } });
    expect(await screen.findByText(/which is the most/)).toBeVisible();
    expect(
      screen.queryByRole("button", { name: "Let another program in" }),
    ).not.toBeInTheDocument();
  });
});
