// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type CreateProcessRequest,
  EnvironmentVariableSchema,
  type PreviewScheduleRequest,
  ProcessKind,
  ProcessSchema,
  ProcessService,
  ProcessState,
  type RemoveEnvironmentVariableRequest,
  type RemoveProcessRequest,
  RuntimeKind,
  RuntimeSchema,
  type SetEnvironmentVariableRequest,
  type UpdateProcessRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ProcessesCard } from "./Processes.tsx";

const when = timestampFromDate(new Date("2027-01-15T12:00:00Z"));
const runtimes = [
  create(RuntimeSchema, { kind: RuntimeKind.NONE }),
  create(RuntimeSchema, { kind: RuntimeKind.NODE, version: "26" }),
  create(RuntimeSchema, { kind: RuntimeKind.NODE, version: "22" }),
  create(RuntimeSchema, { kind: RuntimeKind.PHP, version: "8.4" }),
];

const processes = [
  create(ProcessSchema, {
    id: "p1",
    projectId: "a1",
    name: "api",
    kind: ProcessKind.WEB,
    port: 20000,
    state: ProcessState.DEGRADED,
    reason: "Restarting",
    message:
      "it stopped (exit-code) and starts again in 5 seconds; systemd has started it again 2 times.\nError: Cannot find module 'express'\n    at Module._resolveFilename",
    settings: {
      command: "node server.js",
      folder: "apps/api",
      runtime: { kind: RuntimeKind.NODE, version: "22" },
      healthPath: "/healthz",
      memoryMaxBytes: 256n * 1024n * 1024n,
    },
    environment: [
      create(EnvironmentVariableSchema, { name: "API_KEY", secret: true, updatedAt: when }),
    ],
  }),
  create(ProcessSchema, {
    id: "p2",
    projectId: "a1",
    name: "scheduler",
    kind: ProcessKind.SCHEDULED,
    state: ProcessState.READY,
    settings: {
      command: "php artisan schedule:run",
      runtime: { kind: RuntimeKind.PHP, version: "8.4" },
      schedule: "* * * * *",
      timeZone: "Europe/Paris",
      timeLimitSeconds: 3600,
    },
    nextRuns: [when],
  }),
];

interface Calls {
  create: CreateProcessRequest[];
  update: UpdateProcessRequest[];
  remove: RemoveProcessRequest[];
  set: SetEnvironmentVariableRequest[];
  unset: RemoveEnvironmentVariableRequest[];
  preview: PreviewScheduleRequest[];
}

function api() {
  const calls: Calls = { create: [], update: [], remove: [], set: [], unset: [], preview: [] };
  const transport = createRouterTransport(({ service }) => {
    service(ProcessService, {
      listProcesses: () => ({
        processes,
        runtimes,
        environment: [
          create(EnvironmentVariableSchema, {
            name: "NODE_ENV",
            value: "production",
            updatedAt: when,
          }),
        ],
      }),
      createProcess(req) {
        calls.create.push(req);
        return { process: create(ProcessSchema, { id: "p3", name: req.name }) };
      },
      updateProcess(req) {
        calls.update.push(req);
        return { process: processes[0] };
      },
      removeProcess(req) {
        calls.remove.push(req);
        return {};
      },
      setEnvironmentVariable(req) {
        calls.set.push(req);
        if (req.name === "TAKEN")
          throw new ConnectError(
            "an environment may have 100 variables; remove one first",
            Code.ResourceExhausted,
          );
        return {};
      },
      removeEnvironmentVariable(req) {
        calls.unset.push(req);
        return {};
      },
      previewSchedule(req) {
        calls.preview.push(req);
        if (req.schedule.startsWith("61")) {
          throw new ConnectError(
            'the minute field "61": 61 is out of 0 to 59',
            Code.InvalidArgument,
          );
        }
        return {
          nextRuns: [when, timestampFromDate(new Date("2027-01-15T12:01:00Z"))],
          timerLines: ["*-*-* *:*:00 UTC"],
        };
      },
    });
  });
  return { calls, transport };
}

async function show(canManage = true) {
  const a = api();
  renderWithApi(<ProcessesCard projectId="a1" canManage={canManage} />, a.transport);
  await screen.findByRole("list", { name: "Processes" });
  return a.calls;
}

describe("ProcessesCard", () => {
  it("lists processes with what they run and their state", async () => {
    await show();
    const list = screen.getByRole("list", { name: "Processes" });
    const api = within(list).getAllByRole("listitem")[0] as HTMLElement;
    expect(within(api).getByText("Web app")).toBeInTheDocument();
    expect(within(api).getByText("Degraded")).toBeInTheDocument();
    expect(within(api).getByText(/starts again in 5 seconds.*\(Restarting\)$/)).toBeInTheDocument();
    // Its last output, apart from the sentence, line by line.
    const output = within(api).getByRole("figure", { name: "Its last output" });
    expect(output.querySelector("pre")?.textContent).toBe(
      "Error: Cannot find module 'express'\n    at Module._resolveFilename",
    );
    expect(within(api).getByText("node server.js")).toBeInTheDocument();
    expect(within(api).getByText("Node.js 22", { exact: false })).toBeInTheDocument();
    expect(within(api).getByText("/healthz")).toBeInTheDocument();
    expect(within(api).getByText("at most 256 MiB")).toBeInTheDocument();
    const job = within(list).getAllByRole("listitem")[1] as HTMLElement;
    expect(within(job).getByText("Scheduled")).toBeInTheDocument();
    expect(within(job).getByText("* * * * *")).toBeInTheDocument();
    expect(within(job).getByText(/Europe\/Paris/)).toBeInTheDocument();
    const env = screen.getByRole("region", { name: "Environment of all processes" });
    expect(within(env).getByText("= production")).toBeInTheDocument();
    await expectAccessible();
  });

  it("shows readers no changes", async () => {
    await show(false);
    expect(screen.queryByRole("button", { name: "New process" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Change api" })).toBeNull();
    expect(screen.queryByRole("form", { name: /New variable/ })).toBeNull();
  });

  it("creates a web app", async () => {
    const calls = await show();
    fireEvent.click(screen.getByRole("button", { name: "New process" }));
    const dialog = await screen.findByRole("dialog", { name: "New process" });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Name" }), {
      target: { value: "Api" },
    });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Command" }), {
      target: { value: "node index.js" },
    });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Memory cap, in MiB" }), {
      target: { value: "32" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create process" }));
    await waitFor(() =>
      expect(within(dialog).getByRole("textbox", { name: "Name" })).toHaveAttribute(
        "aria-invalid",
        "true",
      ),
    );
    expect(
      within(dialog).getByText(
        "Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter and not ending with a hyphen.",
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("A memory cap is at least 64 MiB.")).toBeInTheDocument();
    expect(calls.create).toHaveLength(0);

    fireEvent.change(within(dialog).getByRole("textbox", { name: "Name" }), {
      target: { value: "web" },
    });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Memory cap, in MiB" }), {
      target: { value: "512" },
    });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Runtime" }), {
      target: { value: `${RuntimeKind.NODE}:22` },
    });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Health-check path" }), {
      target: { value: "/up" },
    });
    await expectAccessible();
    fireEvent.click(within(dialog).getByRole("button", { name: "Create process" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.create[0]).toMatchObject({
      projectId: "a1",
      name: "web",
      kind: ProcessKind.WEB,
      settings: {
        command: "node index.js",
        runtime: { kind: RuntimeKind.NODE, version: "22" },
        healthPath: "/up",
        memoryMaxBytes: 512n * 1024n * 1024n,
        schedule: "",
      },
    });
  });

  it("creates a scheduled job, with its next runs shown", async () => {
    const calls = await show();
    fireEvent.click(screen.getByRole("button", { name: "New process" }));
    const dialog = await screen.findByRole("dialog", { name: "New process" });
    fireEvent.click(within(dialog).getByRole("radio", { name: "Scheduled job" }));
    expect(await within(dialog).findByRole("list", { name: "Next runs" })).toBeInTheDocument();
    const schedule = within(dialog).getByRole("textbox", { name: "Schedule" });
    fireEvent.change(schedule, { target: { value: "61 * * * *" } });
    expect(await within(dialog).findByText(/61 is out of 0 to 59/)).toBeInTheDocument();
    fireEvent.change(schedule, { target: { value: "*/5 * * * *" } });
    fireEvent.change(within(dialog).getByRole("combobox", { name: "Time zone" }), {
      target: { value: "Europe/Paris" },
    });
    await waitFor(() =>
      expect(calls.preview.at(-1)).toMatchObject({
        schedule: "*/5 * * * *",
        timeZone: "Europe/Paris",
      }),
    );
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Name" }), {
      target: { value: "cleanup" },
    });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Command" }), {
      target: { value: "./cleanup.sh" },
    });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Time limit, in minutes" }), {
      target: { value: "10" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create process" }));
    await waitFor(() => expect(calls.create).toHaveLength(1));
    expect(calls.create[0]).toMatchObject({
      kind: ProcessKind.SCHEDULED,
      settings: {
        schedule: "*/5 * * * *",
        timeZone: "Europe/Paris",
        timeLimitSeconds: 600,
        healthPath: "",
      },
    });
  });

  it("changes and removes a process", async () => {
    const calls = await show();
    fireEvent.click(screen.getByRole("button", { name: "Change api" }));
    const dialog = await screen.findByRole("dialog", { name: "Change api" });
    expect(within(dialog).queryByRole("textbox", { name: "Name" })).toBeNull();
    const cmd = within(dialog).getByRole("textbox", { name: "Command" });
    expect(cmd).toHaveValue("node server.js");
    expect(within(dialog).getByRole("textbox", { name: "Memory cap, in MiB" })).toHaveValue("256");
    fireEvent.change(cmd, { target: { value: "node dist/server.js" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.update).toHaveLength(1));
    expect(calls.update[0]).toMatchObject({
      id: "p1",
      settings: {
        command: "node dist/server.js",
        folder: "apps/api",
        runtime: { kind: RuntimeKind.NODE, version: "22" },
      },
    });

    fireEvent.click(screen.getByRole("button", { name: "Remove api" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove api" }));
    await waitFor(() => expect(calls.remove).toEqual([expect.objectContaining({ id: "p1" })]));
  });

  it("sets and removes environment variables, secrets write-only", async () => {
    const calls = await show();
    const project = screen.getByRole("form", {
      name: "New variable: Environment of all processes",
    });
    fireEvent.change(within(project).getByRole("textbox", { name: "Name" }), {
      target: { value: "PORT" },
    });
    fireEvent.click(within(project).getByRole("button", { name: "Set variable" }));
    expect(await within(project).findByText("PORT is set by Innkeeper.")).toBeInTheDocument();
    fireEvent.change(within(project).getByRole("textbox", { name: "Name" }), {
      target: { value: "DATABASE_URL" },
    });
    fireEvent.click(within(project).getByRole("checkbox", { name: /Secret/ }));
    const value = within(project).getByLabelText("Value");
    expect(value).toHaveAttribute("type", "password");
    fireEvent.change(value, { target: { value: "postgres://u:p@localhost/db" } });
    fireEvent.click(within(project).getByRole("button", { name: "Set variable" }));
    await waitFor(() => expect(calls.set).toHaveLength(1));
    expect(calls.set[0]).toMatchObject({
      projectId: "a1",
      processId: "",
      name: "DATABASE_URL",
      secret: true,
    });

    // A process's own, shown on demand; its secret's value never.
    fireEvent.click(screen.getAllByRole("button", { name: "Environment" })[0] as HTMLElement);
    const own = await screen.findByRole("region", { name: "Environment of api" });
    expect(within(own).getByText(/secret, set/)).toBeInTheDocument();
    fireEvent.click(within(own).getByRole("button", { name: "Remove API_KEY" }));
    await waitFor(() =>
      expect(calls.unset).toEqual([expect.objectContaining({ processId: "p1", name: "API_KEY" })]),
    );

    // The server's refusal.
    fireEvent.change(within(project).getByRole("textbox", { name: "Name" }), {
      target: { value: "TAKEN" },
    });
    fireEvent.click(within(project).getByRole("button", { name: "Set variable" }));
    expect(await within(project).findByText(/may have 100 variables/)).toBeInTheDocument();
  });
});
