// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type CreateProcessRequest,
  EnvironmentVariableSchema,
  type PreviewScheduleRequest,
  ProcessKind,
  ProcessRunState,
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
const earlier = timestampFromDate(new Date("2027-01-15T11:00:00Z"));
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
      buildCommand: "npm ci && npm run build",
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
  /** How often the processes were listed. */
  lists: number;
  control: string[];
  create: CreateProcessRequest[];
  update: UpdateProcessRequest[];
  remove: RemoveProcessRequest[];
  set: SetEnvironmentVariableRequest[];
  unset: RemoveEnvironmentVariableRequest[];
  preview: PreviewScheduleRequest[];
}

/** A fake API; builds are the states of api's builds, newest first. */
function api(builds: ProcessRunState[] = []) {
  const calls: Calls = {
    lists: 0,
    control: [],
    create: [],
    update: [],
    remove: [],
    set: [],
    unset: [],
    preview: [],
  };
  const transport = createRouterTransport(({ service }) => {
    service(ProcessService, {
      listProcesses() {
        calls.lists++;
        return {
          processes,
          runtimes,
          environment: [
            create(EnvironmentVariableSchema, {
              name: "NODE_ENV",
              value: "production",
              updatedAt: when,
            }),
          ],
        };
      },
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
      startProcess(req) {
        calls.control.push(`start ${req.id}`);
        return { process: processes[0] };
      },
      stopProcess(req) {
        calls.control.push(`stop ${req.id}`);
        return { process: processes[0] };
      },
      restartProcess(req) {
        calls.control.push(`restart ${req.id}`);
        if (req.id === "p2")
          throw new ConnectError("a scheduled job runs on its schedule", Code.InvalidArgument);
        return {};
      },
      readProcessLog(req) {
        calls.control.push(`log ${req.id} ${req.lines} ${req.runId}`.trim());
        return {
          lines: [
            { time: when, text: "listening on 127.0.0.1:20000" },
            { time: when, text: "<script>alert(1)</script>" },
          ],
          truncated: true,
          readAt: when,
        };
      },
      runProcess(req) {
        calls.control.push(`run ${req.id}`);
        if (calls.control.filter((c) => c.startsWith("run ")).length > 1)
          throw new ConnectError("scheduler is running already", Code.InvalidArgument);
        return {};
      },
      listProcessRuns(req) {
        calls.control.push(`runs ${req.id}`);
        return {
          runs: [
            {
              id: "r2",
              state: ProcessRunState.FAILED,
              startedAt: when,
              endedAt: timestampFromDate(new Date("2027-01-15T12:00:42Z")),
              exitStatus: 7,
            },
            { id: "r1", state: ProcessRunState.TIMED_OUT, startedAt: earlier, endedAt: when },
          ],
          readAt: when,
        };
      },
      buildProcess(req) {
        calls.control.push(`build ${req.id}`);
        builds.unshift(ProcessRunState.RUNNING);
        return {};
      },
      stopProcessBuild(req) {
        calls.control.push(`stop build ${req.id}`);
        builds[0] = ProcessRunState.STOPPED;
        return {};
      },
      readProcessBuild(req) {
        calls.control.push(`read build ${req.id} ${req.lines}`);
        const state = builds[0];
        if (state === undefined) return { readAt: when };
        return {
          build: {
            id: `b${builds.length}`,
            state,
            startedAt: earlier,
            endedAt: state === ProcessRunState.RUNNING ? undefined : when,
            exitStatus: state === ProcessRunState.FAILED ? 1 : undefined,
          },
          lines: [{ time: earlier, text: "> vite build" }],
          readAt: when,
        };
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
  return { builds, calls, transport };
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
    expect(
      await within(project).findByText("PORT is set by the server itself."),
    ).toBeInTheDocument();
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

  it("shows a process's logs, to readers too, and fetches them again", async () => {
    const calls = await show(false);
    const api = screen.getAllByRole("listitem")[0] as HTMLElement;
    fireEvent.click(within(api).getByRole("button", { name: "Logs of api" }));
    const output = await within(api).findByRole("region", { name: "Output of api" });
    expect(output).toHaveTextContent("listening on 127.0.0.1:20000");
    // Text, not markup.
    expect(output).toHaveTextContent("<script>alert(1)</script>");
    expect(within(api).getByText(/^The latest 2 lines, read/)).toBeInTheDocument();
    fireEvent.click(within(api).getByRole("button", { name: "Fetch again" }));
    await waitFor(() => expect(calls.control.filter((c) => c === "log p1 200")).toHaveLength(2));
    // Readers get no controls.
    expect(within(api).queryByRole("button", { name: "Stop api" })).toBeNull();
    await expectAccessible();
  });

  it("stops, starts and restarts a process", async () => {
    const calls = await show();
    const items = screen.getAllByRole("listitem");
    const api = items[0] as HTMLElement;
    fireEvent.click(within(api).getByRole("button", { name: "Restart api" }));
    await waitFor(() => expect(calls.control).toContain("restart p1"));
    fireEvent.click(within(api).getByRole("button", { name: "Stop api" }));
    await waitFor(() => expect(calls.control).toContain("stop p1"));
    // A scheduled job runs on its schedule: it has no restart.
    const job = items[1] as HTMLElement;
    expect(within(job).queryByRole("button", { name: "Restart scheduler" })).toBeNull();
    expect(within(job).getByRole("button", { name: "Stop scheduler" })).toBeInTheDocument();
  });

  it("shows a job's runs, to readers too, with each one's output", async () => {
    const calls = await show(false);
    const job = screen.getAllByRole("listitem")[1] as HTMLElement;
    expect(within(job).queryByRole("button", { name: "Run scheduler now" })).toBeNull();
    expect(within(job).queryByRole("button", { name: "Logs of scheduler" })).toBeNull();
    fireEvent.click(within(job).getByRole("button", { name: "Runs of scheduler" }));
    const list = await within(job).findByRole("list", { name: "Last runs of scheduler" });
    const runs = within(list).getAllByRole("listitem");
    expect(runs).toHaveLength(2);
    expect(within(runs[0] as HTMLElement).getByText("Failed")).toBeInTheDocument();
    expect(
      within(runs[0] as HTMLElement).getByText("exit status 7, took 42 s"),
    ).toBeInTheDocument();
    expect(
      within(runs[1] as HTMLElement).getByText("ended at its time limit, took 1 h"),
    ).toBeInTheDocument();
    fireEvent.click(
      within(runs[0] as HTMLElement).getByRole("button", { name: /^Output of the run of/ }),
    );
    const output = await within(job).findByRole("region", { name: /^Output of the run of/ });
    expect(output).toHaveTextContent("listening on");
    expect(calls.control).toContain("log p2 200 r2");
    await expectAccessible();
  });

  it("runs a job now, and shows its runs", async () => {
    const calls = await show();
    const items = screen.getAllByRole("listitem");
    const job = items[1] as HTMLElement;
    // Only jobs have runs.
    expect(within(items[0] as HTMLElement).queryByRole("button", { name: /now$/ })).toBeNull();
    fireEvent.click(within(job).getByRole("button", { name: "Run scheduler now" }));
    await within(job).findByRole("list", { name: "Last runs of scheduler" });
    expect(calls.control).toContain("run p2");
    expect(calls.control.filter((c) => c === "runs p2")).toHaveLength(1);
    // Refused while one goes on.
    await waitFor(() =>
      expect(within(job).getByRole("button", { name: "Run scheduler now" })).toBeEnabled(),
    );
    fireEvent.click(within(job).getByRole("button", { name: "Run scheduler now" }));
    expect(await within(job).findByText(/running already/i)).toBeInTheDocument();
  });

  it("reads runs and logs again each time they open, and after a run by hand", async () => {
    const calls = await show();
    const [api, job] = screen.getAllByRole("listitem") as HTMLElement[];
    const reads = (what: string) => calls.control.filter((c) => c === what).length;
    const toggle = (item: HTMLElement | undefined, name: string) =>
      fireEvent.click(within(item as HTMLElement).getByRole("button", { name }));
    toggle(job, "Runs of scheduler");
    await within(job as HTMLElement).findByRole("list", { name: "Last runs of scheduler" });
    expect(reads("runs p2")).toBe(1);
    // Open already: the run asked for shows.
    toggle(job, "Run scheduler now");
    await waitFor(() => expect(reads("runs p2")).toBe(2));

    toggle(api, "Logs of api");
    await within(api as HTMLElement).findByRole("region", { name: "Output of api" });
    toggle(api, "Logs of api");
    toggle(api, "Logs of api");
    await waitFor(() => expect(reads("log p1 200")).toBe(2));
  });

  it("builds a process, shows its output and stops it", async () => {
    const calls = await show();
    const [api, job] = screen.getAllByRole("listitem") as [HTMLElement, HTMLElement];
    // Without a build command there is nothing to build.
    expect(within(job).queryByRole("button", { name: /build/i })).toBeNull();

    fireEvent.click(within(api).getByRole("button", { name: "Last build of api" }));
    const build = await within(api).findByRole("region", { name: "Last build of api" });
    expect(await within(build).findByText("No build yet.")).toBeInTheDocument();
    expect(within(build).queryByRole("button", { name: "Stop build" })).toBeNull();

    // The section is open already: the build asked for shows.
    fireEvent.click(within(api).getByRole("button", { name: "Build and restart api" }));
    expect(await within(api).findByText("Building")).toBeInTheDocument();
    expect(calls.control).toContain("build p1");
    expect(
      within(api).getByRole("region", { name: "Output of the build of api" }),
    ).toHaveTextContent("> vite build");
    await expectAccessible();

    const lists = calls.lists;
    fireEvent.click(within(api).getByRole("button", { name: "Stop build" }));
    expect(await within(api).findByText("Stopped")).toBeInTheDocument();
    expect(within(api).getByText("ended before it finished, took 1 h")).toBeInTheDocument();
    expect(calls.control).toContain("stop build p1");
    // Its process may have changed with its end.
    await waitFor(() => expect(calls.lists).toBeGreaterThan(lists));
    expect(within(api).queryByRole("button", { name: "Stop build" })).toBeNull();
  });

  it("follows a build that goes on, and shows how it failed", async () => {
    const a = api([ProcessRunState.RUNNING]);
    // As a reader, who may look only.
    renderWithApi(<ProcessesCard projectId="a1" canManage={false} />, a.transport);
    const item = (await screen.findAllByRole("listitem"))[0] as HTMLElement;
    expect(within(item).queryByRole("button", { name: /^Build/ })).toBeNull();
    fireEvent.click(within(item).getByRole("button", { name: "Last build of api" }));
    expect(await within(item).findByText("Building")).toBeInTheDocument();
    expect(within(item).queryByRole("button", { name: "Stop build" })).toBeNull();
    a.builds[0] = ProcessRunState.FAILED;
    expect(
      await within(item).findByText("exit status 1, took 1 h", undefined, { timeout: 4_000 }),
    ).toBeInTheDocument();
  });

  it("offers a build without a restart for a stopped process", async () => {
    const first = processes[0] as (typeof processes)[number];
    first.stopped = true;
    try {
      await show();
      const item = screen.getAllByRole("listitem")[0] as HTMLElement;
      expect(within(item).queryByRole("button", { name: "Build and restart api" })).toBeNull();
      fireEvent.click(within(item).getByRole("button", { name: "Build api" }));
      expect(await within(item).findByText(/stays so after a build/)).toBeInTheDocument();
    } finally {
      first.stopped = false;
    }
  });

  it("offers Start for a stopped process", async () => {
    const a = api();
    const first = processes[0] as (typeof processes)[number];
    first.stopped = true;
    first.state = ProcessState.STOPPED;
    try {
      renderWithApi(<ProcessesCard projectId="a1" canManage />, a.transport);
      const list = await screen.findByRole("list", { name: "Processes" });
      const item = within(list).getAllByRole("listitem")[0] as HTMLElement;
      expect(within(item).getByText("Stopped")).toBeInTheDocument();
      expect(within(item).getByText("It is stopped until you start it.")).toBeInTheDocument();
      expect(within(item).queryByRole("button", { name: "Restart api" })).toBeNull();
      fireEvent.click(within(item).getByRole("button", { name: "Start api" }));
      await waitFor(() => expect(a.calls.control).toContain("start p1"));
    } finally {
      first.stopped = false;
      first.state = ProcessState.DEGRADED;
    }
  });
});
