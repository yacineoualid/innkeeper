// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type Job,
  JobErrorSchema,
  JobSchema,
  JobService,
  JobState,
  ListJobsResponseSchema,
  RetryJobResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { JobList } from "./JobList.tsx";

const failed = create(JobSchema, {
  id: 3n,
  kind: "event",
  state: JobState.DISCARDED,
  attempt: 10,
  maxAttempts: 10,
  argsJson: '{"subscriber": "mailer", "event": {"type": "invoice.paid"}}',
  errors: [create(JobErrorSchema, { attempt: 10, message: "mail server said no" })],
  finalizedAt: { seconds: 1n },
});
const waiting = create(JobSchema, {
  id: 2n,
  kind: "cleanup",
  state: JobState.AVAILABLE,
  maxAttempts: 10,
});
const done = create(JobSchema, {
  id: 1n,
  kind: "cleanup",
  state: JobState.COMPLETED,
  attempt: 1,
  maxAttempts: 10,
  outputJson: '{"sessions": 4}',
  finalizedAt: { seconds: 1n },
});

function server(jobs: Job[]) {
  const calls = { list: vi.fn(), retry: vi.fn(), cancel: vi.fn() };
  const transport = createRouterTransport(({ service }) => {
    service(JobService, {
      listJobs: (req) => {
        calls.list(req.states, req.beforeId);
        const shown = jobs.filter(
          (j) =>
            (req.states.length === 0 || req.states.includes(j.state)) &&
            (req.beforeId === 0n || j.id < req.beforeId),
        );
        // Two jobs a page, to see paging.
        return create(ListJobsResponseSchema, {
          jobs: shown.slice(0, 2),
          nextBeforeId: shown.length > 2 ? (shown[1]?.id ?? 0n) : 0n,
        });
      },
      retryJob: (req) => {
        calls.retry(req.id);
        return create(RetryJobResponseSchema, {});
      },
      cancelJob: (req) => {
        calls.cancel(req.id);
        throw new ConnectError("this job has already finished", Code.FailedPrecondition);
      },
    });
  });
  return { transport, calls };
}

describe("JobList", () => {
  it("lists jobs newest first and loads older ones", async () => {
    const { transport } = server([failed, waiting, done]);
    renderWithApi(<JobList canManage={false} />, transport);
    expect(await screen.findByText("Deliver invoice.paid to mailer")).toBeInTheDocument();
    const list = () => within(screen.getByRole("list", { name: "Jobs" }));
    expect(list().getByText("Failed")).toBeInTheDocument();
    expect(list().getByText("Last error: mail server said no")).toBeInTheDocument();
    expect(list().getByText("Waiting")).toBeInTheDocument();
    expect(list().queryByText("Completed")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Load older jobs" }));
    expect(await list().findByText("Completed")).toBeInTheDocument();
    expect(screen.getByText(/"sessions": 4/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Retry|Cancel/ })).not.toBeInTheDocument();
  });

  it("filters by state", async () => {
    const { transport, calls } = server([failed, waiting, done]);
    renderWithApi(<JobList canManage={false} />, transport);
    await screen.findByText("Deliver invoice.paid to mailer");
    fireEvent.change(screen.getByLabelText("Show"), { target: { value: "failing" } });
    expect(await screen.findByText("Deliver invoice.paid to mailer")).toBeInTheDocument();
    expect(calls.list).toHaveBeenLastCalledWith([JobState.RETRYABLE, JobState.DISCARDED], 0n);
    const list = within(screen.getByRole("list", { name: "Jobs" }));
    await vi.waitFor(() => expect(list.queryByText("Waiting")).not.toBeInTheDocument());
    expect(list.getByText("Failed")).toBeInTheDocument();
  });

  it("retries and cancels jobs for managers", async () => {
    const { transport, calls } = server([failed, waiting]);
    renderWithApi(<JobList canManage />, transport);
    fireEvent.click(await screen.findByRole("button", { name: "Retry job 3" }));
    await vi.waitFor(() => expect(calls.retry).toHaveBeenCalledWith(3n));
    expect(screen.queryByRole("button", { name: "Cancel job 3" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Cancel job 2" }));
    const item = screen.getByText("cleanup #2").closest("li") as HTMLElement;
    expect(await within(item).findByRole("alert")).toHaveTextContent(
      "This job has already finished.",
    );
    expect(calls.cancel).toHaveBeenCalledWith(2n);
  });
});
