// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type CheckComposeFileRequest,
  ComposeFindingKind,
  type ContainerApp,
  ContainerAppSchema,
  ContainerAppService,
  ContainerServiceState,
  type CreateContainerAppRequest,
  ImageUpdateState,
  ProcessState,
  type ReadContainerLogRequest,
  type RemoveContainerAppRequest,
  type RemoveRegistryLoginRequest,
  type RestartContainerAppRequest,
  type SetRegistryLoginRequest,
  type UpdateContainerAppRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ContainerAppsCard } from "./ContainerApps.tsx";

// CodeMirror needs a real layout, which jsdom does not have.
vi.mock("./CodeEditor.tsx", async () => {
  const { useEffect, useRef } = await import("react");
  return {
    CodeEditor({
      initial,
      label,
      onChange,
      handle,
    }: {
      initial: string;
      label: string;
      onChange: () => void;
      handle: { current: { text(): string; focus(): void } | null };
    }) {
      const box = useRef<HTMLTextAreaElement>(null);
      useEffect(() => {
        handle.current = { text: () => box.current?.value ?? "", focus() {} };
      }, [handle]);
      return <textarea ref={box} aria-label={label} defaultValue={initial} onChange={onChange} />;
    },
  };
});

const when = timestampFromDate(new Date("2026-12-22T09:00:00Z"));

const shop = create(ContainerAppSchema, {
  id: "c1",
  projectId: "a1",
  name: "shop",
  file: "services: {}\n# saved",
  variables: [
    { name: "DB_PASSWORD", secret: true, updatedAt: when },
    { name: "SITE", value: "shop.example", updatedAt: when },
    { name: "OLD", value: "x", updatedAt: when },
  ],
  services: [
    {
      name: "db",
      image: "docker.io/library/postgres:16",
      ports: [{ containerPort: 5432, port: 20001 }],
      volumes: ["data"],
      state: ContainerServiceState.RUNNING,
    },
    {
      name: "web",
      image: "ghcr.io/example/shop:2",
      ports: [{ containerPort: 80, port: 20002 }],
      folders: ["config"],
      state: ContainerServiceState.RESTARTING,
      message: "it stopped (exit-code) and starts again in 5 seconds",
    },
  ],
  findings: [
    {
      kind: ComposeFindingKind.NO_EFFECT,
      service: "web",
      key: "container_name",
      message: "Innkeeper names the containers",
    },
    {
      kind: ComposeFindingKind.NO_EFFECT,
      service: "db",
      key: "container_name",
      message: "Innkeeper names the containers",
    },
  ],
  state: ProcessState.DEGRADED,
  reason: "Restarting",
  message: "the service web stopped (exit-code) and starts again in 5 seconds\ncannot open config",
});

interface Calls {
  check: CheckComposeFileRequest[];
  create: CreateContainerAppRequest[];
  update: UpdateContainerAppRequest[];
  remove: RemoveContainerAppRequest[];
  login: SetRegistryLoginRequest[];
  logout: RemoveRegistryLoginRequest[];
  restart: RestartContainerAppRequest[];
  log: ReadContainerLogRequest[];
  control: string[];
}

/** A fake API: a file with "privileged" in it is refused. */
function api(apps: ContainerApp[] = [shop], offline = false) {
  const calls: Calls = {
    check: [],
    create: [],
    update: [],
    remove: [],
    login: [],
    logout: [],
    restart: [],
    log: [],
    control: [],
  };
  const answer = <T,>(value: T): T => {
    if (offline)
      throw new ConnectError(
        "the project's server is not connected; try again once it is online",
        Code.FailedPrecondition,
      );
    return value;
  };
  const transport = createRouterTransport(({ service }) => {
    service(ContainerAppService, {
      listContainerApps: () => ({
        apps,
        registryLogins: [{ server: "ghcr.io", username: "me", updatedAt: when }],
      }),
      checkComposeFile(req) {
        calls.check.push(req);
        const isSet = (name: string) =>
          req.setVariables.some((v) => v.name === name) ||
          (req.appId !== "" &&
            shop.variables.some((v) => v.name === name) &&
            !req.removeVariables.includes(name));
        return {
          services: [
            { name: "web", image: "docker.io/library/nginx:1", ports: [{ containerPort: 80 }] },
          ],
          findings: req.file.includes("privileged")
            ? [
                {
                  kind: ComposeFindingKind.REFUSED,
                  service: "web",
                  key: "privileged",
                  message: "a container never gets the server's own rights",
                },
              ]
            : [],
          variables: [
            { name: "DB_PASSWORD", required: true, set: isSet("DB_PASSWORD") },
            { name: "SITE", defaultValue: "example.com", set: isSet("SITE") },
          ],
        };
      },
      createContainerApp(req) {
        calls.create.push(req);
        if (req.file.includes("privileged"))
          throw new ConnectError(
            "the Compose file cannot be used. web, privileged: a container never gets the server's own rights",
            Code.InvalidArgument,
          );
        return { app: shop };
      },
      updateContainerApp(req) {
        calls.update.push(req);
        return { app: shop };
      },
      startContainerApp(req) {
        calls.control.push(`start ${req.id}`);
        return { app: shop };
      },
      stopContainerApp(req) {
        calls.control.push(`stop ${req.id}`);
        return { app: shop };
      },
      restartContainerApp(req) {
        calls.restart.push(req);
        return answer({});
      },
      updateContainerImages(req) {
        calls.control.push(`update ${req.id}`);
        return answer({});
      },
      readContainerLog(req) {
        calls.log.push(req);
        return answer({
          lines: [{ time: when, text: "listening on :80" }],
          truncated: true,
          readAt: when,
        });
      },
      readVolumeSizes: () =>
        answer({ volumes: [{ name: "data", sizeBytes: 5n * 1024n * 1024n }], readAt: when }),
      removeContainerApp(req) {
        calls.remove.push(req);
        return {};
      },
      setRegistryLogin(req) {
        calls.login.push(req);
        return {};
      },
      removeRegistryLogin(req) {
        calls.logout.push(req);
        return {};
      },
    });
  });
  return { calls, transport };
}

const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));

describe("ContainerAppsCard", () => {
  it("shows an app's services, what has no effect, and its state", async () => {
    const { transport } = api();
    const { container } = renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    const services = await screen.findByRole("list", { name: "Services of shop" });
    expect(within(services).getByText("postgres:16")).toBeInTheDocument();
    expect(within(services).getByText("ghcr.io/example/shop:2")).toBeInTheDocument();
    expect(within(services).getByText("80 (20002 on the server)")).toBeInTheDocument();
    expect(within(services).getByText("~/containers/shop/config")).toBeInTheDocument();
    expect(screen.getByText("Degraded")).toBeInTheDocument();
    // What is wrong is said once, at the service, with its output.
    const [db, web] = within(services).getAllByRole("listitem");
    expect(db).toHaveTextContent("Running");
    expect(web).toHaveTextContent("Restarting");
    expect(web).toHaveTextContent("It stopped (exit-code) and starts again in 5 seconds.");
    expect(within(web as HTMLElement).getByRole("figure")).toHaveTextContent("cannot open config");
    expect(screen.getAllByRole("figure")).toHaveLength(1);
    expect(screen.queryByText(/The service web/)).not.toBeInTheDocument();
    expect(screen.getByText("One part of the file has no effect")).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "No effect", hidden: true })).toHaveTextContent(
      "container_name in web, db: Innkeeper names the containers.",
    );
    expect(screen.getByText("ghcr.io")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("creates an app, with the variables its file uses", async () => {
    const { calls, transport } = api([]);
    const { container } = renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    expect(await screen.findByText("No container apps yet")).toBeInTheDocument();
    click("New container app");
    fireEvent.change(await screen.findByRole("textbox", { name: "Compose file" }), {
      target: { value: "services: {web: {image: nginx}}" },
    });
    // Once read: its services, and a field per variable.
    const services = await screen.findByRole("list", { name: "Services" });
    expect(within(services).getByText("nginx:1")).toBeInTheDocument();
    const password = screen.getByLabelText("DB_PASSWORD");
    expect(password).toHaveAttribute("type", "password");
    expect(screen.getByLabelText("DB_PASSWORD is a secret")).toBeChecked();
    expect(screen.getByLabelText("SITE is a secret")).not.toBeChecked();
    expect(screen.getByText("Empty for the file's own: example.com")).toBeInTheDocument();
    await expectAccessible(container);

    type("DB_PASSWORD", "hunter2");
    type("SITE", "shop.example");
    await waitFor(() => expect(calls.check.at(-1)?.setVariables).toHaveLength(2));
    // A secret's value is not sent for a check.
    expect(calls.check.at(-1)?.setVariables).toMatchObject([
      { name: "DB_PASSWORD", value: "", secret: true },
      { name: "SITE", value: "shop.example", secret: false },
    ]);

    click("Create container app");
    expect(await screen.findByText(/Use 2 to 32 lowercase letters/)).toBeInTheDocument();
    expect(calls.create).toHaveLength(0);
    type("Name", "shop");
    click("Create container app");
    await waitFor(() => expect(calls.create).toHaveLength(1));
    expect(calls.create[0]).toMatchObject({
      projectId: "a1",
      name: "shop",
      file: "services: {web: {image: nginx}}",
      setVariables: [
        { name: "DB_PASSWORD", value: "hunter2", secret: true },
        { name: "SITE", value: "shop.example", secret: false },
      ],
    });
    await waitFor(() =>
      expect(screen.queryByRole("form", { name: "New container app" })).not.toBeInTheDocument(),
    );
  });

  it("says what in the file is refused, before and after saving", async () => {
    const { calls, transport } = api([]);
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "New container app" }));
    fireEvent.change(await screen.findByRole("textbox", { name: "Compose file" }), {
      target: { value: "services: {web: {image: nginx, privileged: true}}" },
    });
    expect(await screen.findByRole("list", { name: "Must change" })).toHaveTextContent(
      "privileged in web: A container never gets the server's own rights.",
    );
    type("Name", "shop");
    click("Create container app");
    expect(await screen.findByRole("alert")).toHaveTextContent("The Compose file cannot be used");
    expect(calls.create).toHaveLength(1);
  });

  it("changes an app, keeps its secrets, and removes what the file no longer uses", async () => {
    const { calls, transport } = api();
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Change shop" }));
    const file = await screen.findByRole("textbox", { name: "Compose file" });
    expect(file).toHaveValue(shop.file);
    expect(await screen.findByText(/A secret is set/)).toBeInTheDocument();
    expect(screen.getByLabelText("DB_PASSWORD")).toHaveValue("");
    expect(screen.getByLabelText("DB_PASSWORD is a secret")).toBeDisabled();
    expect(screen.getByLabelText("SITE")).toHaveValue("shop.example");
    fireEvent.click(await screen.findByRole("button", { name: "Remove OLD" }));
    type("SITE", "new.example");
    fireEvent.change(file, { target: { value: "services: {web: {image: nginx:2}}" } });
    click("Save");
    await waitFor(() => expect(calls.update).toHaveLength(1));
    expect(calls.update[0]).toMatchObject({
      id: "c1",
      file: "services: {web: {image: nginx:2}}",
      setVariables: [{ name: "SITE", value: "new.example", secret: false }],
      removeVariables: ["OLD"],
    });
  });

  it("asks before it drops changes", async () => {
    const { transport } = api();
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Change shop" }));
    const file = await screen.findByRole("textbox", { name: "Compose file" });
    fireEvent.change(file, { target: { value: "x" } });
    click("Cancel");
    expect(await screen.findByRole("dialog", { name: "Discard your changes?" })).toBeVisible();
    click("Discard changes");
    expect(await screen.findByRole("button", { name: "Change shop" })).toBeInTheDocument();
  });

  it("removes an app, and its data only if asked", async () => {
    const { calls, transport } = api();
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Remove shop" }));
    // With its size, from the server.
    expect(await screen.findByLabelText("Delete its data too: data (5.0 MiB)")).not.toBeChecked();
    click("Remove shop");
    await waitFor(() => expect(calls.remove).toHaveLength(1));
    expect(calls.remove[0]).toMatchObject({ id: "c1", deleteVolumes: false });
  });

  it("deletes the data with it when asked", async () => {
    // The server does not answer: the volumes are named without a size.
    const { calls, transport } = api([shop], true);
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Remove shop" }));
    fireEvent.click(screen.getByLabelText("Delete its data too: data"));
    click("Remove shop and its data");
    await waitFor(() => expect(calls.remove).toHaveLength(1));
    expect(calls.remove[0]?.deleteVolumes).toBe(true);
  });

  it("shows a service's log, and restarts it or the whole app", async () => {
    const { calls, transport } = api();
    const { container } = renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Logs of web in shop" }));
    const log = await screen.findByRole("region", { name: "Output of web in shop" });
    expect(log).toHaveTextContent("listening on :80");
    expect(screen.getByText(/The latest line, read/)).toBeInTheDocument();
    expect(calls.log[0]).toMatchObject({ id: "c1", service: "web", lines: 200 });
    await expectAccessible(container);

    click("Restart web in shop");
    await waitFor(() => expect(calls.restart).toHaveLength(1));
    expect(calls.restart[0]).toMatchObject({ id: "c1", service: "web" });
    await waitFor(() => expect(screen.getByRole("button", { name: "Restart shop" })).toBeEnabled());
    click("Restart shop");
    await waitFor(() => expect(calls.restart).toHaveLength(2));
    expect(calls.restart[1]?.service).toBe("");
  });

  it("says why a restart did not happen", async () => {
    const { transport } = api([shop], true);
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Restart shop" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("server is not connected");
  });

  it("updates an app's images, once told what that means", async () => {
    const { calls, transport } = api();
    const { container } = renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Update the images of shop" }));
    expect(screen.getByText(/can change an app's data for good/)).toBeInTheDocument();
    expect(calls.control).toEqual([]);
    await expectAccessible(container);
    click("Update the images of shop");
    await waitFor(() => expect(calls.control).toEqual(["update c1"]));
    await waitFor(() => expect(screen.queryByText(/for good/)).not.toBeInTheDocument());
  });

  it("shows how an update goes, and the images that run", async () => {
    const updated = create(ContainerAppSchema, {
      id: "c1",
      name: "shop",
      state: ProcessState.READY,
      services: [
        {
          name: "web",
          image: "docker.io/library/nginx:1",
          state: ContainerServiceState.RUNNING,
          imageDigest: `sha256:${"0123456789ab".padEnd(64, "0")}`,
          imageCreatedAt: when,
        },
      ],
      imageUpdate: { state: ImageUpdateState.RUNNING, at: when },
    });
    const { transport } = api([updated]);
    const { container } = renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    expect(await screen.findByText(/The app runs on meanwhile/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Update the images of shop" })).toBeDisabled();
    expect(screen.getByText("sha256:0123456789ab, made December 22, 2026")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("stops an app, and starts a stopped one", async () => {
    const { calls, transport } = api();
    const { unmount } = renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    expect(screen.queryByRole("button", { name: "Start shop" })).not.toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Stop shop" }));
    await waitFor(() => expect(calls.control).toEqual(["stop c1"]));
    unmount();

    const stopped = create(ContainerAppSchema, {
      id: "c1",
      name: "shop",
      stopped: true,
      state: ProcessState.STOPPED,
      services: [{ name: "web", state: ContainerServiceState.STOPPED }],
    });
    const second = api([stopped]);
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, second.transport);
    expect(await screen.findByText("It is stopped until you start it.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Restart/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Logs of web in shop" })).toBeInTheDocument();
    click("Start shop");
    await waitFor(() => expect(second.calls.control).toEqual(["start c1"]));
  });

  it("sets and removes a registry login", async () => {
    const { calls, transport } = api();
    renderWithApi(<ContainerAppsCard projectId="a1" canManage />, transport);
    await screen.findByText("Registry logins");
    type("Registry", "docker.io");
    type("User name", "me");
    type("Password or access token", "t0ken");
    click("Set login");
    await waitFor(() => expect(calls.login).toHaveLength(1));
    expect(calls.login[0]).toMatchObject({
      projectId: "a1",
      server: "docker.io",
      username: "me",
      password: "t0ken",
    });
    await waitFor(() => expect(screen.getByLabelText("Password or access token")).toHaveValue(""));
    click("Remove the login for ghcr.io");
    await waitFor(() => expect(calls.logout[0]?.server).toBe("ghcr.io"));
  });

  it("only shows to someone who cannot manage", async () => {
    const { transport } = api();
    const { container } = renderWithApi(
      <ContainerAppsCard projectId="a1" canManage={false} />,
      transport,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Compose file of shop" }));
    expect(screen.getByText(/# saved/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Logs of web in shop" })).toBeInTheDocument();
    for (const name of [/^New/, /^Change/, /^Remove/, /^Set login/, /^Stop/, /^Restart/, /^Update/])
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    await expectAccessible(container);
  });
});
