// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  BackupService,
  BackupState,
  type CreateDatabaseRequest,
  CreateDatabaseResponseSchema,
  type CreateDatabaseUserRequest,
  CreateDatabaseUserResponseSchema,
  DatabaseEngine,
  DatabaseGrantSchema,
  DatabasePreset,
  DatabaseSchema,
  DatabaseService,
  DatabaseSizeSchema,
  DatabaseState,
  DatabaseUserSchema,
  ListDatabasesResponseSchema,
  type OpenDatabaseToolRequest,
  OpenDatabaseToolResponseSchema,
  ReadDatabaseSizesResponseSchema,
  RemoveDatabaseResponseSchema,
  RemoveDatabaseUserResponseSchema,
  ResetDatabasePasswordResponseSchema,
  type SetDatabaseGrantsRequest,
  SetDatabaseGrantsResponseSchema,
  SiteService,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../../StepUp.tsx";
import { expectAccessible, loadWindows, renderWithApi, signedIn } from "../../test-utils.tsx";
import { Bases } from "./Bases.tsx";

const shop = create(DatabaseSchema, {
  id: "d1",
  projectId: "a1",
  engine: DatabaseEngine.MARIADB,
  name: "alice_shop",
  host: "localhost",
  port: 3306,
  state: DatabaseState.DEGRADED,
  reason: "EngineNotAvailable",
  message: "this version of the agent does not install MariaDB yet",
  createdAt: timestampFromDate(new Date("2026-12-19T10:00:00Z")),
});

const app = create(DatabaseSchema, {
  id: "d2",
  projectId: "a1",
  engine: DatabaseEngine.POSTGRESQL,
  name: "alice_app",
  host: "127.0.0.1",
  port: 5433,
  state: DatabaseState.READY,
});

const shopUser = create(DatabaseUserSchema, {
  id: "u1",
  projectId: "a1",
  engine: DatabaseEngine.MARIADB,
  name: "alice_shop",
  connectionLimit: 20,
  state: DatabaseState.READY,
  grants: [
    create(DatabaseGrantSchema, {
      databaseId: "d1",
      databaseName: "alice_shop",
      preset: DatabasePreset.ALL,
    }),
  ],
});

const password = "Abcdefghijklmnopqrstuv12";
const night = timestampFromDate(new Date("2026-12-19T02:00:00Z"));

function api(
  calls: Record<string, (req: unknown) => void>,
  databases = [shop, app],
  /** Those in the newest backup; null without any backup. */
  kept: string[] | null = ["alice_shop"],
) {
  return createRouterTransport(({ service }) => {
    signedIn(service, { customers: [{ customerId: "c1", name: "Alice", role: "owner" }] });
    service(SiteService, {
      listSites: () => ({
        sites: [
          { id: "s1", name: "tulips" },
          { id: "s2", name: "blog" },
        ],
      }),
    });
    service(BackupService, {
      listBackups: () => ({
        backups: kept
          ? [
              { id: "b2", state: BackupState.FAILED, startedAt: night },
              { id: "b1", state: BackupState.SUCCEEDED, startedAt: night, endedAt: night },
            ]
          : [],
      }),
      listBackupDatabases: () => ({
        databases: (kept ?? []).map((name) => ({ engine: "mariadb", name })),
      }),
    });
    service(DatabaseService, {
      findDatabaseUses: () => ({ uses: [{ databaseId: "d1", siteIds: ["s1"] }] }),
      listDatabases: () => create(ListDatabasesResponseSchema, { databases, users: [shopUser] }),
      readDatabaseSizes: () =>
        create(ReadDatabaseSizesResponseSchema, {
          sizes: [create(DatabaseSizeSchema, { databaseId: "d1", bytes: 3_250_000n })],
        }),
      createDatabase: (req: CreateDatabaseRequest) => {
        calls.createDatabase?.(req);
        const d = create(DatabaseSchema, {
          id: "d3",
          engine: req.engine,
          name: `alice_${req.name}`,
          host: "localhost",
          port: 3306,
        });
        const user = req.userName
          ? create(DatabaseUserSchema, { id: "u3", name: `alice_${req.userName}` })
          : undefined;
        return create(CreateDatabaseResponseSchema, {
          database: d,
          user,
          password: user ? password : "",
        });
      },
      removeDatabase: (req) => {
        calls.removeDatabase?.(req);
        return create(RemoveDatabaseResponseSchema, {});
      },
      createDatabaseUser: (req: CreateDatabaseUserRequest) => {
        calls.createUser?.(req);
        if (req.name === "taken") {
          throw new ConnectError("a MariaDB user is already named alice_taken", Code.AlreadyExists);
        }
        return create(CreateDatabaseUserResponseSchema, {
          user: create(DatabaseUserSchema, { id: "u4", name: `alice_${req.name}` }),
          password,
        });
      },
      setDatabaseGrants: (req: SetDatabaseGrantsRequest) => {
        calls.setGrants?.(req);
        return create(SetDatabaseGrantsResponseSchema, { user: shopUser });
      },
      resetDatabasePassword: (req) => {
        calls.reset?.(req);
        return create(ResetDatabasePasswordResponseSchema, { user: shopUser, password });
      },
      openDatabaseTool: (req: OpenDatabaseToolRequest) => {
        calls.openTool?.(req);
        if (req.engine === DatabaseEngine.POSTGRESQL) {
          throw new ConnectError("the project's server did not answer", Code.FailedPrecondition);
        }
        return create(OpenDatabaseToolResponseSchema, {
          url: "https://db.203-0-113-10.sslip.io/phpmyadmin/signon.php",
          ticket: "T".repeat(43),
        });
      },
      removeDatabaseUser: (req) => {
        calls.removeUser?.(req);
        return create(RemoveDatabaseUserResponseSchema, {});
      },
    });
  });
}

const project = create(AccountSchema, { id: "a1", name: "alice" });

/** The page as the router has it: what is open stands in the address. */
function Routed({ canManage }: { canManage: boolean }) {
  const [item, part] = useLocation().pathname.split("/").slice(5);
  return <Bases project={project} canManage={canManage} item={item || undefined} part={part} />;
}

function show(
  calls: Record<string, (req: unknown) => void>,
  {
    canManage = true,
    databases,
    kept,
  }: { canManage?: boolean; databases?: (typeof shop)[]; kept?: string[] | null } = {},
) {
  renderWithApi(
    <StepUpProvider>
      <Routed canManage={canManage} />
    </StepUpProvider>,
    api(calls, databases, kept),
    "/panel/projects/a1/databases",
  );
}

/** Opens a database or a user at the side, and there what is behind a line of it. */
async function open(list: string, name: string, line?: RegExp) {
  const all = await screen.findByRole("list", { name: list });
  fireEvent.click(within(all).getByRole("button", { name }));
  const side = within(await screen.findByRole("dialog", { name }));
  if (line) fireEvent.click(side.getByRole("button", { name: line }));
  return side;
}

beforeAll(loadWindows);

describe("a project's databases", () => {
  it("lists them with what uses each, and their users with what each may do", async () => {
    show({}, { canManage: false });
    const list = await screen.findByRole("list", { name: "Databases" });
    expect(screen.getByText("Two. Apps from our list make their own.")).toBeVisible();
    const [first, second] = within(list).getAllByRole("listitem");
    // The size and the site come from their server, for those that it knows.
    await waitFor(() =>
      expect(first).toHaveTextContent(
        /^alice_shopDegradedMariaDB\. For the site tulips.*does not install MariaDB yet\. \(EngineNotAvailable\)3\.1 MiB$/,
      ),
    );
    expect(second).toHaveTextContent(/^alice_appPostgreSQL$/);
    const users = screen.getByRole("list", { name: "Database users" });
    expect(users).toHaveTextContent("alice_shopEverything in alice_shop");
    // Readers change nothing.
    expect(screen.queryByRole("button", { name: /^(Add|Look inside)/ })).toBeNull();
    await expectAccessible();
    const side = await open("Databases", "alice_shop");
    expect(side.getAllByRole("definition").map((d) => d.textContent)).toEqual([
      "the site tulips",
      "3.1 MiB",
      "alice_shop (all)",
      "localhost",
      "3306",
    ]);
    expect(side.queryByRole("button", { name: /^(Remove|Look)/ })).toBeNull();
    await expectAccessible();
  });

  it("adds one in a small window", async () => {
    const createDatabase = vi.fn();
    show({ createDatabase }, { databases: [] });
    expect(await screen.findByText(/^There is none yet\./)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Add a database" }));
    const window = within(await screen.findByRole("dialog", { name: "Add a database" }));
    fireEvent.change(await window.findByLabelText("What is it for?"), { target: { value: "WP" } });
    fireEvent.click(window.getByRole("button", { name: "Add it" }));
    expect(await window.findByText(password)).toBeInTheDocument();
    expect(createDatabase).toHaveBeenCalledWith(
      expect.objectContaining({ projectId: "a1", name: "wp", userName: "wp" }),
    );
    fireEvent.click(window.getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByText(password)).not.toBeInTheDocument();
  });

  it("adds a user with a way into the databases of its kind", async () => {
    const createUser = vi.fn();
    show({ createUser });
    fireEvent.click(await screen.findByRole("button", { name: "Add a user" }));
    const side = within(await screen.findByRole("dialog", { name: "Add a user" }));
    // MariaDB first: only the MariaDB database is offered.
    expect(side.getByLabelText("Access to alice_shop")).toBeVisible();
    expect(side.queryByLabelText("Access to alice_app")).toBeNull();
    fireEvent.change(side.getByLabelText("Access to alice_shop"), {
      target: { value: String(DatabasePreset.READ_ONLY) },
    });
    // A refusal from the server shows in the form.
    fireEvent.change(side.getByLabelText("User name"), { target: { value: "taken" } });
    fireEvent.click(side.getByRole("button", { name: "Add this user" }));
    expect(await side.findByText(/already named alice_taken/)).toBeVisible();
    await expectAccessible();
    fireEvent.change(side.getByLabelText("User name"), { target: { value: "report" } });
    fireEvent.click(side.getByRole("button", { name: "Add this user" }));
    // The password takes the place of the form. It is there once.
    expect(await side.findByLabelText("Password")).toHaveValue(password);
    expect(createUser).toHaveBeenLastCalledWith(
      expect.objectContaining({
        engine: DatabaseEngine.MARIADB,
        name: "report",
        grants: [expect.objectContaining({ databaseId: "d1", preset: DatabasePreset.READ_ONLY })],
      }),
    );
    fireEvent.click(side.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("changes what a user may do, makes a new password, and removes them", async () => {
    const setGrants = vi.fn();
    const reset = vi.fn();
    const removeUser = vi.fn();
    show({ setGrants, reset, removeUser });
    const side = await open("Database users", "alice_shop", /^What they may do/);
    const access = side.getByLabelText("Access to alice_shop");
    expect(access).toHaveValue(String(DatabasePreset.ALL));
    fireEvent.change(access, { target: { value: String(DatabasePreset.UNSPECIFIED) } });
    fireEvent.click(side.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(setGrants).toHaveBeenCalledWith(expect.objectContaining({ userId: "u1", grants: [] })),
    );
    await waitFor(() => expect(side.queryByRole("button", { name: "Save" })).toBeNull());

    fireEvent.click(side.getByRole("button", { name: /^A new password/ }));
    expect(reset).not.toHaveBeenCalled();
    fireEvent.click(side.getByRole("button", { name: "Make a new password for alice_shop" }));
    expect(await side.findByLabelText("Password")).toHaveValue(password);
    expect(reset).toHaveBeenCalledWith(expect.objectContaining({ userId: "u1" }));
    await expectAccessible();

    fireEvent.click(side.getByRole("button", { name: /^Remove them/ }));
    fireEvent.click(side.getByRole("button", { name: "Remove alice_shop" }));
    await waitFor(() =>
      expect(removeUser).toHaveBeenCalledWith(expect.objectContaining({ id: "u1" })),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says before it removes one what needs it, and whether one can have it back", async () => {
    const removeDatabase = vi.fn();
    show({ removeDatabase });
    await screen.findByText(/For the site tulips/);
    const side = await open("Databases", "alice_shop", /^Remove it/);
    expect(side.getByText("tulips uses it, and stops working without it.")).toBeVisible();
    expect(
      await side.findByText(
        /It is in the newest backup, from .*: from there, you can have it back\./,
      ),
    ).toBeVisible();
    const confirm = side.getByRole("button", { name: "Remove this database" });
    expect(confirm).toBeDisabled();
    fireEvent.change(side.getByLabelText("Type alice_shop to confirm"), {
      target: { value: "alice_shop" },
    });
    expect(confirm).toBeEnabled();
    await expectAccessible();
    fireEvent.click(confirm);
    await waitFor(() =>
      expect(removeDatabase).toHaveBeenCalledWith(expect.objectContaining({ id: "d1" })),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("promises no backup that there is not", async () => {
    show({}, { kept: ["alice_old"] });
    const side = await open("Databases", "alice_shop", /^Remove it/);
    expect(await side.findByText(/It is not in the newest backup, from /)).toBeVisible();
  });

  it("says so if there is no backup at all", async () => {
    show({}, { kept: null });
    const side = await open("Databases", "alice_app", /^Remove it/);
    expect(
      await side.findByText(/There is no backup of it, so nobody can bring it back/),
    ).toBeVisible();
    // Nobody knows of a site that uses it, so none is named.
    expect(side.queryByText(/without it/)).toBeNull();
  });

  it("opens a tool in a new tab, with the ticket after the #", async () => {
    const openTool = vi.fn();
    const tab = { opener: {} as unknown, location: { href: "" }, close: vi.fn() };
    const open = vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    try {
      show({ openTool });
      fireEvent.click(await screen.findByRole("button", { name: "Look inside: alice_shop" }));
      // The tab opens on the click, before the answer, cut off from the panel.
      expect(open).toHaveBeenCalledWith("", "_blank");
      expect(tab.opener).toBeNull();
      await waitFor(() =>
        expect(tab.location.href).toBe(
          `https://db.203-0-113-10.sslip.io/phpmyadmin/signon.php#${"T".repeat(43)}`,
        ),
      );
      expect(openTool).toHaveBeenCalledWith(
        expect.objectContaining({ projectId: "a1", engine: DatabaseEngine.MARIADB }),
      );
      await expectAccessible();
      // A failure closes the tab and says why.
      fireEvent.click(screen.getByRole("button", { name: "Look inside: alice_app" }));
      expect(await screen.findByText("The project's server did not answer.")).toBeInTheDocument();
      expect(tab.close).toHaveBeenCalled();
    } finally {
      open.mockRestore();
    }
  });

  it("offers a link when the browser blocks the tab", async () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    try {
      show({});
      fireEvent.click(await screen.findByRole("button", { name: "Look inside: alice_shop" }));
      const link = await screen.findByRole("link", { name: "Open phpMyAdmin" });
      expect(link).toHaveAttribute(
        "href",
        `https://db.203-0-113-10.sslip.io/phpmyadmin/signon.php#${"T".repeat(43)}`,
      );
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
      expect(screen.getByText(/blocked the new tab/)).toBeInTheDocument();
      await expectAccessible();
    } finally {
      open.mockRestore();
    }
  });
});
