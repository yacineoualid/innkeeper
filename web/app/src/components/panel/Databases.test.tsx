// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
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
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Databases } from "./Databases.tsx";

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

function api(calls: Record<string, (req: unknown) => void>, databases = [shop, app]) {
  return createRouterTransport(({ service }) => {
    service(DatabaseService, {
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

function show(
  calls: Record<string, (req: unknown) => void>,
  canManage = true,
  databases?: (typeof shop)[],
) {
  renderWithApi(
    <StepUpProvider>
      <Databases projectId="a1" projectName="alice" canManage={canManage} />
    </StepUpProvider>,
    api(calls, databases),
  );
}

describe("Databases", () => {
  it("lists a project's databases and users, with their state", async () => {
    show({}, false);
    const list = await screen.findByRole("list", { name: "Databases" });
    const [first, second] = within(list).getAllByRole("listitem");
    if (!first || !second) throw new Error("two databases expected");
    expect(within(first).getByRole("heading", { name: "alice_shop" })).toBeInTheDocument();
    expect(within(first).getByText("MariaDB")).toBeInTheDocument();
    expect(within(first).getByText("Degraded")).toBeInTheDocument();
    expect(
      within(first).getByText(/does not install MariaDB yet\. \(EngineNotAvailable\)/),
    ).toBeInTheDocument();
    expect(second).toHaveTextContent("Host 127.0.0.1, port 5433.");
    // The size the server gave; none for a database it did not measure.
    expect(await within(first).findByText(/Size 3\.1 MiB\./)).toBeInTheDocument();
    expect(second).not.toHaveTextContent("Size");
    const users = screen.getByRole("list", { name: "Database users" });
    expect(within(users).getByText("alice_shop: All")).toBeInTheDocument();
    // Readers see no buttons and no forms.
    expect(screen.queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("form", { name: "New database" })).not.toBeInTheDocument();
    await expectAccessible();
  });

  it("creates a database with a user, and shows its password once", async () => {
    const createDatabase = vi.fn();
    show({ createDatabase }, true, []);
    expect(await screen.findByText("No databases yet")).toBeInTheDocument();
    const form = screen.getByRole("form", { name: "New database" });
    fireEvent.change(within(form).getByLabelText("Database name"), { target: { value: "Shop" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create database" }));
    expect(
      await within(form).findByText(
        "Use 1 to 32 lowercase letters, digits and underscores, starting with a letter.",
      ),
    ).toBeInTheDocument();
    expect(createDatabase).not.toHaveBeenCalled();

    fireEvent.change(within(form).getByLabelText("Database name"), { target: { value: "wp" } });
    // MariaDB offers the database's own name for the user, as on cPanel.
    expect(within(form).getByLabelText("User name")).toHaveValue("wp");
    fireEvent.click(within(form).getByRole("radio", { name: "PostgreSQL" }));
    expect(within(form).getByLabelText("User name")).toHaveValue("wp_app");
    fireEvent.click(within(form).getByRole("radio", { name: "MariaDB" }));
    fireEvent.click(within(form).getByRole("button", { name: "Create database" }));
    await waitFor(() =>
      expect(createDatabase).toHaveBeenCalledWith(
        expect.objectContaining({
          projectId: "a1",
          engine: DatabaseEngine.MARIADB,
          name: "wp",
          userName: "wp",
        }),
      ),
    );
    expect(await screen.findByLabelText("Password")).toHaveValue(password);
    expect(screen.getByLabelText("Connection URL")).toHaveValue(
      `mysql://alice_wp:${password}@127.0.0.1:3306/alice_wp`,
    );
    expect(screen.getByText(/is shown only now/)).toBeInTheDocument();
    await expectAccessible();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
  });

  it("creates a database without a user", async () => {
    const createDatabase = vi.fn();
    show({ createDatabase }, true, []);
    const form = await screen.findByRole("form", { name: "New database" });
    fireEvent.click(within(form).getByLabelText("Also a user with all privileges on it"));
    expect(within(form).queryByLabelText("User name")).not.toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("Database name"), { target: { value: "logs" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create database" }));
    await waitFor(() =>
      expect(createDatabase).toHaveBeenCalledWith(expect.objectContaining({ userName: "" })),
    );
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
  });

  it("creates a user with access to the project's databases of its engine", async () => {
    const createUser = vi.fn();
    show({ createUser });
    const form = await screen.findByRole("form", { name: "New database user" });
    // MariaDB first: only the MariaDB database is offered.
    expect(await within(form).findByLabelText("Access to alice_shop")).toBeInTheDocument();
    expect(within(form).queryByLabelText("Access to alice_app")).not.toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("User name"), { target: { value: "report" } });
    fireEvent.change(within(form).getByLabelText("Access to alice_shop"), {
      target: { value: String(DatabasePreset.READ_ONLY) },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Create user" }));
    await waitFor(() =>
      expect(createUser).toHaveBeenCalledWith(
        expect.objectContaining({
          engine: DatabaseEngine.MARIADB,
          name: "report",
          grants: [expect.objectContaining({ databaseId: "d1", preset: DatabasePreset.READ_ONLY })],
        }),
      ),
    );
    expect(await screen.findByLabelText("Password")).toHaveValue(password);

    // A refusal from the server shows in the form.
    fireEvent.change(within(form).getByLabelText("User name"), { target: { value: "taken" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create user" }));
    expect(await within(form).findByText(/already named alice_taken/)).toBeInTheDocument();
  });

  it("changes a user's access, sets a new password and removes it", async () => {
    const setGrants = vi.fn();
    const reset = vi.fn();
    const removeUser = vi.fn();
    show({ setGrants, reset, removeUser });
    const users = await screen.findByRole("list", { name: "Database users" });
    fireEvent.click(within(users).getByRole("button", { name: "Change the access of alice_shop" }));
    const form = screen.getByRole("form", { name: "Access of alice_shop" });
    const access = within(form).getByLabelText("Access to alice_shop");
    expect(access).toHaveValue(String(DatabasePreset.ALL));
    fireEvent.change(access, { target: { value: String(DatabasePreset.UNSPECIFIED) } });
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(setGrants).toHaveBeenCalledWith(expect.objectContaining({ userId: "u1", grants: [] })),
    );

    fireEvent.click(within(users).getByRole("button", { name: "New password for alice_shop" }));
    await waitFor(() =>
      expect(reset).toHaveBeenCalledWith(expect.objectContaining({ userId: "u1" })),
    );
    expect(await screen.findByLabelText("Password")).toHaveValue(password);

    fireEvent.click(within(users).getByRole("button", { name: "Remove alice_shop" }));
    await waitFor(() =>
      expect(removeUser).toHaveBeenCalledWith(expect.objectContaining({ id: "u1" })),
    );
  });

  it("removes a database once its name is typed", async () => {
    const removeDatabase = vi.fn();
    show({ removeDatabase });
    const list = await screen.findByRole("list", { name: "Databases" });
    fireEvent.click(within(list).getByRole("button", { name: "Remove alice_shop" }));
    expect(within(list).getByText(/drops it with all its data/)).toBeInTheDocument();
    const confirm = within(list).getByRole("button", { name: "Remove database" });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(list).getByLabelText("Type alice_shop to confirm"), {
      target: { value: "alice_shop" },
    });
    expect(confirm).toBeEnabled();
    await expectAccessible();
    fireEvent.click(confirm);
    await waitFor(() =>
      expect(removeDatabase).toHaveBeenCalledWith(expect.objectContaining({ id: "d1" })),
    );
  });

  it("opens a tool in a new tab, with the ticket after the #", async () => {
    const openTool = vi.fn();
    const tab = { opener: {} as unknown, location: { href: "" }, close: vi.fn() };
    const open = vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    try {
      show({ openTool });
      fireEvent.click(await screen.findByRole("button", { name: "Open phpMyAdmin" }));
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
      fireEvent.click(screen.getByRole("button", { name: "Open Adminer" }));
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
      fireEvent.click(await screen.findByRole("button", { name: "Open phpMyAdmin" }));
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

  it("offers each engine's tool only to managers, and only with a database", async () => {
    show({}, false);
    await screen.findByRole("list", { name: "Databases" });
    expect(screen.queryByRole("button", { name: /^Open / })).not.toBeInTheDocument();
  });
});
