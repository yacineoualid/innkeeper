// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  CatalogService,
  ContainerAppService,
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
  SiteService,
  type UpdateProcessRequest,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../../test-utils.tsx";
import { Apps } from "./Apps.tsx";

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
    signedIn(service, { customers: [{ customerId: "c1", name: "Annas Bakery", role: "owner" }] });
    service(ContainerAppService, { listContainerApps: () => ({}) });
    service(CatalogService, {
      listCatalogApps: () => ({
        apps: [{ id: "umami", name: "Umami", summary: "Counts visitors." }],
      }),
    });
    service(SiteService, {
      listSites: () => ({
        sites: [
          { id: "s1", name: "shop", previewDomain: "shop.example", appProcessId: "p1" },
          { id: "s2", name: "blog", pathRoutes: [{ prefix: "/api", processId: "p1" }] },
        ],
      }),
    });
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

const project = create(AccountSchema, { id: "a1", name: "bakery" });

/** The page as the router has it: what is open stands in the address. */
function Routed({ canManage }: { canManage: boolean }) {
  const [item, part] = useLocation().pathname.split("/").slice(5);
  return <Apps project={project} canManage={canManage} item={item || undefined} part={part} />;
}

function start(a: ReturnType<typeof api>, canManage: boolean, at = "") {
  return renderWithApi(
    <Routed canManage={canManage} />,
    a.transport,
    `/panel/projects/a1/apps${at}`,
  );
}

async function show(canManage = true) {
  const a = api();
  start(a, canManage);
  await screen.findByRole("list", { name: "What runs" });
  return a.calls;
}

const row = (n: number) =>
  within(screen.getByRole("list", { name: "What runs", hidden: true })).getAllByRole("listitem", {
    hidden: true,
  })[n] as HTMLElement;

/** Opens one of them at the side, and there what is behind a line of it. */
async function open(name: string, line?: RegExp) {
  if (!screen.queryByRole("dialog", { name })) {
    fireEvent.click(await screen.findByRole("button", { name }));
  }
  const side = await screen.findByRole("dialog", { name });
  if (line) fireEvent.click(within(side).getByRole("button", { name: line }));
  return within(side);
}

describe("what runs in a project", () => {
  it("lists all of it, what has trouble first, and says what each is", async () => {
    await show();
    expect(
      screen.getByText("One thing runs here besides the websites, and one has trouble."),
    ).toBeVisible();
    await waitFor(() =>
      expect(row(0)).toHaveTextContent(
        /^apiA Node\.js 22 app\. It answers at shop\.example, and at one moreHas trouble Read why$/,
      ),
    );
    expect(row(1)).toHaveTextContent(/^schedulerA job, every minuteWaits Next .*Run it now$/);
    const known = screen.getByRole("list", { name: "Variables of all" });
    expect(known).toHaveTextContent("NODE_ENV production");
    await expectAccessible();
  });

  it("opens one at the side, with all that is known of it", async () => {
    await show();
    const side = await open("api");
    expect(side.getByText(/starts again in 5 seconds.*\(Restarting\)$/)).toBeVisible();
    // Its last output, apart from the sentence, line by line.
    const output = side.getByRole("figure", { name: "Its last output" });
    expect(output.querySelector("pre")?.textContent).toBe(
      "Error: Cannot find module 'express'\n    at Module._resolveFilename",
    );
    expect(side.getByText("node server.js")).toBeVisible();
    expect(side.getByText("/healthz")).toBeVisible();
    expect(side.getByText("at most 256 MiB")).toBeVisible();
    await expectAccessible();
    fireEvent.click(side.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const job = await open("scheduler");
    expect(job.getByText("* * * * *")).toBeVisible();
    expect(job.getByText(/Europe\/Paris/)).toBeVisible();
  });

  it("shows readers no changes", async () => {
    await show(false);
    expect(screen.queryByRole("button", { name: "Add an app" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Run it now/ })).toBeNull();
    const side = await open("api", /^What it alone knows/);
    expect(side.queryByRole("button", { name: /^(Change it|Remove it|Stop)/ })).toBeNull();
    expect(side.queryByRole("form", { name: /New variable/ })).toBeNull();
  });

  it("goes to where the reason is", async () => {
    const calls = await show();
    fireEvent.click(screen.getByRole("button", { name: "Read why: api" }));
    const side = within(await screen.findByRole("dialog", { name: "api" }));
    expect(await side.findByRole("region", { name: "Output of api" })).toBeVisible();
    expect(calls.control).toContain("log p1 200");
  });

  it("adds a web app of one's own", async () => {
    const calls = await show();
    const add = await adding();
    fireEvent.change(add.getByRole("textbox", { name: "Name" }), { target: { value: "Api" } });
    fireEvent.change(add.getByRole("textbox", { name: "Command" }), {
      target: { value: "node index.js" },
    });
    fireEvent.change(add.getByRole("textbox", { name: "Memory cap, in MiB" }), {
      target: { value: "32" },
    });
    fireEvent.click(add.getByRole("button", { name: "Add it" }));
    await waitFor(() =>
      expect(add.getByRole("textbox", { name: "Name" })).toHaveAttribute("aria-invalid", "true"),
    );
    expect(add.getByText(/^Use 2 to 32 lowercase letters, digits and hyphens/)).toBeVisible();
    expect(add.getByText("A memory cap is at least 64 MiB.")).toBeVisible();
    expect(calls.create).toHaveLength(0);

    fireEvent.change(add.getByRole("textbox", { name: "Name" }), { target: { value: "web" } });
    fireEvent.change(add.getByRole("textbox", { name: "Memory cap, in MiB" }), {
      target: { value: "512" },
    });
    fireEvent.change(add.getByRole("combobox", { name: "Runtime" }), {
      target: { value: `${RuntimeKind.NODE}:22` },
    });
    fireEvent.change(add.getByRole("textbox", { name: "Health-check path" }), {
      target: { value: "/up" },
    });
    await expectAccessible();
    fireEvent.click(add.getByRole("button", { name: "Add it" }));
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

  it("adds a job, with its next runs shown", async () => {
    const calls = await show();
    const add = await adding();
    fireEvent.click(add.getByRole("radio", { name: "Scheduled job" }));
    expect(await add.findByRole("list", { name: "Next runs" })).toBeVisible();
    const schedule = add.getByRole("textbox", { name: "Schedule" });
    fireEvent.change(schedule, { target: { value: "61 * * * *" } });
    expect(await add.findByText(/61 is out of 0 to 59/)).toBeVisible();
    fireEvent.change(schedule, { target: { value: "*/5 * * * *" } });
    fireEvent.change(add.getByRole("combobox", { name: "Time zone" }), {
      target: { value: "Europe/Paris" },
    });
    await waitFor(() =>
      expect(calls.preview.at(-1)).toMatchObject({
        schedule: "*/5 * * * *",
        timeZone: "Europe/Paris",
      }),
    );
    fireEvent.change(add.getByRole("textbox", { name: "Name" }), { target: { value: "cleanup" } });
    fireEvent.change(add.getByRole("textbox", { name: "Command" }), {
      target: { value: "./cleanup.sh" },
    });
    fireEvent.change(add.getByRole("textbox", { name: "Time limit, in minutes" }), {
      target: { value: "10" },
    });
    fireEvent.click(add.getByRole("button", { name: "Add it" }));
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

  it("changes one, and removes it", async () => {
    const calls = await show();
    const side = await open("api", /^Change it/);
    expect(side.queryByRole("textbox", { name: "Name" })).toBeNull();
    const cmd = side.getByRole("textbox", { name: "Command" });
    expect(cmd).toHaveValue("node server.js");
    expect(side.getByRole("textbox", { name: "Memory cap, in MiB" })).toHaveValue("256");
    fireEvent.change(cmd, { target: { value: "node dist/server.js" } });
    fireEvent.click(side.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.update).toHaveLength(1));
    expect(calls.update[0]).toMatchObject({
      id: "p1",
      settings: {
        command: "node dist/server.js",
        folder: "apps/api",
        runtime: { kind: RuntimeKind.NODE, version: "22" },
      },
    });
    await waitFor(() => expect(side.queryByRole("textbox", { name: "Command" })).toBeNull());
    fireEvent.click(side.getByRole("button", { name: /^Remove it/ }));
    expect(side.getByText(/Sites that lead to it answer with an error/)).toBeVisible();
    fireEvent.click(side.getByRole("button", { name: "Remove api" }));
    await waitFor(() => expect(calls.remove).toEqual([expect.objectContaining({ id: "p1" })]));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("sets and removes the variables of all, secrets write-only", async () => {
    const calls = await show();
    fireEvent.click(screen.getByRole("button", { name: "Change them" }));
    const all = within(await screen.findByRole("dialog", { name: "What all of them know" }));
    expect(all.getByText("= production")).toBeVisible();
    fireEvent.change(all.getByRole("textbox", { name: "Name" }), { target: { value: "PORT" } });
    fireEvent.click(all.getByRole("button", { name: "Set variable" }));
    expect(await all.findByText("PORT is set by the server itself.")).toBeVisible();
    fireEvent.change(all.getByRole("textbox", { name: "Name" }), {
      target: { value: "DATABASE_URL" },
    });
    fireEvent.click(all.getByRole("checkbox", { name: /Secret/ }));
    const value = all.getByLabelText("Value");
    expect(value).toHaveAttribute("type", "password");
    fireEvent.change(value, { target: { value: "postgres://u:p@localhost/db" } });
    await expectAccessible();
    fireEvent.click(all.getByRole("button", { name: "Set variable" }));
    await waitFor(() => expect(calls.set).toHaveLength(1));
    expect(calls.set[0]).toMatchObject({
      projectId: "a1",
      processId: "",
      name: "DATABASE_URL",
      secret: true,
    });
    // The server's refusal.
    fireEvent.change(all.getByRole("textbox", { name: "Name" }), { target: { value: "TAKEN" } });
    fireEvent.click(all.getByRole("button", { name: "Set variable" }));
    expect(await all.findByText(/may have 100 variables/)).toBeVisible();
    fireEvent.click(all.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    // Its own; the value of its secret never.
    const side = await open("api", /^What it alone knows/);
    expect(side.getByText(/secret, set/)).toBeVisible();
    fireEvent.click(side.getByRole("button", { name: "Remove API_KEY" }));
    await waitFor(() =>
      expect(calls.unset).toEqual([expect.objectContaining({ processId: "p1", name: "API_KEY" })]),
    );
  });

  it("shows what one wrote, to readers too, and fetches it again", async () => {
    const calls = await show(false);
    const side = await open("api", /^What it wrote/);
    const output = await side.findByRole("region", { name: "Output of api" });
    expect(output).toHaveTextContent("listening on 127.0.0.1:20000");
    // Text, not markup.
    expect(output).toHaveTextContent("<script>alert(1)</script>");
    expect(side.getByText(/^The latest 2 lines, read/)).toBeVisible();
    fireEvent.click(side.getByRole("button", { name: "Fetch again" }));
    await waitFor(() => expect(calls.control.filter((c) => c === "log p1 200")).toHaveLength(2));
    await expectAccessible();
  });

  it("stops and restarts one", async () => {
    const calls = await show();
    const side = await open("api");
    fireEvent.click(side.getByRole("button", { name: "Restart: api" }));
    await waitFor(() => expect(calls.control).toContain("restart p1"));
    await waitFor(() => expect(side.getByRole("button", { name: "Stop: api" })).toBeEnabled());
    fireEvent.click(side.getByRole("button", { name: "Stop: api" }));
    await waitFor(() => expect(calls.control).toContain("stop p1"));
    fireEvent.click(side.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // A job runs on its schedule: it has no restart.
    const job = await open("scheduler");
    expect(job.queryByRole("button", { name: "Restart: scheduler" })).toBeNull();
    expect(job.getByRole("button", { name: "Stop: scheduler" })).toBeVisible();
  });

  it("shows how a job went, to readers too, with what each run said", async () => {
    const calls = await show(false);
    // Beside the list, in a sentence and a small chart.
    const jobs = within(screen.getByRole("list", { name: "Jobs" }));
    expect(
      await jobs.findByText(/Of the last two runs, two failed, the last time on /),
    ).toBeVisible();
    fireEvent.click(jobs.getByRole("button", { name: "What it said: scheduler" }));
    const side = within(await screen.findByRole("dialog", { name: "scheduler" }));
    expect(side.queryByRole("button", { name: /^Run it now/ })).toBeNull();
    const list = await side.findByRole("list", { name: "Last runs of scheduler" });
    const runs = within(list).getAllByRole("listitem");
    expect(runs).toHaveLength(2);
    expect(within(runs[0] as HTMLElement).getByText("Failed")).toBeVisible();
    expect(within(runs[0] as HTMLElement).getByText("exit status 7, took 42 s")).toBeVisible();
    expect(
      within(runs[1] as HTMLElement).getByText("ended at its time limit, took 1 h"),
    ).toBeVisible();
    fireEvent.click(
      within(runs[0] as HTMLElement).getByRole("button", { name: /^Output of the run of/ }),
    );
    const output = await side.findByRole("region", { name: /^Output of the run of/ });
    expect(output).toHaveTextContent("listening on");
    expect(calls.control).toContain("log p2 200 r2");
    await expectAccessible();
  });

  it("runs a job from the list, and shows how that goes", async () => {
    const calls = await show();
    fireEvent.click(screen.getByRole("button", { name: "Run it now: scheduler" }));
    const side = within(await screen.findByRole("dialog", { name: "scheduler" }));
    await side.findByRole("list", { name: "Last runs of scheduler" });
    expect(calls.control).toContain("run p2");
    // Refused while one goes on.
    fireEvent.click(side.getByRole("button", { name: "Run it now: scheduler" }));
    expect(await side.findByText(/running already/i)).toBeVisible();
  });

  it("reads what one wrote again each time it opens", async () => {
    const calls = await show();
    const reads = () => calls.control.filter((c) => c === "log p1 200").length;
    const side = await open("api", /^What it wrote/);
    await side.findByRole("region", { name: "Output of api" });
    expect(reads()).toBe(1);
    fireEvent.click(side.getByRole("button", { name: /^What it wrote/ }));
    fireEvent.click(side.getByRole("button", { name: /^What it wrote/ }));
    await waitFor(() => expect(reads()).toBe(2));
  });

  it("builds one, shows what that says, and stops it", async () => {
    const calls = await show();
    const side = await open("api", /^How it is built/);
    const build = within(await side.findByRole("region", { name: "Last build of api" }));
    expect(await build.findByText("No build yet.")).toBeVisible();
    expect(build.queryByRole("button", { name: "Stop build" })).toBeNull();

    fireEvent.click(side.getByRole("button", { name: "Build and restart api" }));
    expect(await side.findByText("Building")).toBeVisible();
    expect(calls.control).toContain("build p1");
    expect(side.getByRole("region", { name: "Output of the build of api" })).toHaveTextContent(
      "> vite build",
    );
    await expectAccessible();

    const lists = calls.lists;
    fireEvent.click(side.getByRole("button", { name: "Stop build" }));
    expect(await side.findByText("ended before it finished, took 1 h")).toBeVisible();
    expect(calls.control).toContain("stop build p1");
    // Its process may have changed with its end.
    await waitFor(() => expect(calls.lists).toBeGreaterThan(lists));
    expect(side.queryByRole("button", { name: "Stop build" })).toBeNull();
    fireEvent.click(side.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // Without a build command there is nothing to build.
    const job = await open("scheduler");
    expect(job.queryByRole("button", { name: /build|built/i })).toBeNull();
  });

  it("follows a build that goes on, and shows how it failed", async () => {
    const a = api([ProcessRunState.RUNNING]);
    // As a reader, who may look only.
    start(a, false, "/api");
    const side = within(await screen.findByRole("dialog", { name: "api" }));
    fireEvent.click(side.getByRole("button", { name: /^How it is built/ }));
    expect(side.queryByRole("button", { name: /^Build/ })).toBeNull();
    expect(await side.findByText("Building")).toBeVisible();
    expect(side.queryByRole("button", { name: "Stop build" })).toBeNull();
    a.builds[0] = ProcessRunState.FAILED;
    expect(
      await side.findByText("exit status 1, took 1 h", undefined, { timeout: 4_000 }),
    ).toBeVisible();
  });

  it("starts one that is stopped, and builds it without that", async () => {
    const a = api();
    const first = processes[0] as (typeof processes)[number];
    first.stopped = true;
    first.state = ProcessState.STOPPED;
    try {
      start(a, true);
      expect(
        await screen.findByText("One thing runs here besides the websites, and one is stopped."),
      ).toBeVisible();
      fireEvent.click(screen.getByRole("button", { name: "Start: api" }));
      await waitFor(() => expect(a.calls.control).toContain("start p1"));
      const side = await open("api", /^How it is built/);
      expect(side.getByText("It is stopped until you start it.")).toBeVisible();
      expect(side.queryByRole("button", { name: "Restart: api" })).toBeNull();
      fireEvent.click(side.getByRole("button", { name: "Build api" }));
      // The build that was asked for shows in place of the last one.
      await waitFor(() => expect(side.getByText(/stays so after a build/)).toBeVisible());
    } finally {
      first.stopped = false;
      first.state = ProcessState.DEGRADED;
    }
  });
});

/** Opens the way to an app of one's own. */
async function adding() {
  fireEvent.click(screen.getByRole("button", { name: "Add an app" }));
  const side = within(await screen.findByRole("dialog", { name: "Add an app" }));
  expect(await side.findByRole("link", { name: "Install Umami" })).toHaveAttribute(
    "href",
    "/panel/projects/a1/new-site/umami",
  );
  fireEvent.click(side.getByRole("button", { name: /^Your own app/ }));
  return side;
}
