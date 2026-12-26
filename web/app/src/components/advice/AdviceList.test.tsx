// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type Advice,
  AdviceGrade,
  AdviceSchema,
  AdviceService,
  AiService,
  type ExplainedAdviceSchema,
  PutAwaySchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { AdviceCard, ConsoleAdvice, ProjectAdviceCard } from "./AdviceList.tsx";

function api(first: Advice[]) {
  let advice = first;
  const asked: string[] = [];
  const away = (id: string, reason?: string) => {
    advice = advice.map((a) =>
      a.id === id
        ? create(AdviceSchema, {
            ...a,
            putAway:
              reason === undefined
                ? undefined
                : create(PutAwaySchema, {
                    by: "Ada",
                    reason,
                    at: timestampFromDate(new Date("2026-12-26T10:00:00Z")),
                  }),
          })
        : a,
    );
    return {};
  };
  const transport = createRouterTransport(({ service }) => {
    service(AdviceService, {
      listAdvice: () => ({ advice }),
      listProjectAdvice: () => ({ advice: advice.filter((a) => a.projectId) }),
      putAdviceAway: (r) => {
        asked.push(`away ${r.id} ${r.reason}`);
        return away(r.id, r.reason);
      },
      takeAdviceBack: (r) => {
        asked.push(`back ${r.id}`);
        return away(r.id);
      },
      putProjectAdviceAway: (r) => {
        asked.push(`away ${r.projectId} ${r.adviceId} ${r.reason}`);
        return away(r.adviceId, r.reason);
      },
      takeProjectAdviceBack: (r) => {
        asked.push(`back ${r.projectId} ${r.adviceId}`);
        return away(r.adviceId);
      },
    });
  });
  return { transport, asked };
}

const some = () => [
  create(AdviceSchema, {
    id: "files:p1",
    grade: AdviceGrade.NOW,
    title: "Files look harmful",
    why: "They look like what intruders leave behind.",
    what: "Set them aside.",
    link: "/panel/projects/p1/security",
    projectId: "p1",
    projectName: "shop",
    details: ["sites/a/public/x.php"],
  }),
  create(AdviceSchema, {
    id: "ssh-passwords:n1",
    grade: AdviceGrade.SOON,
    title: "SSH lets people in with a password",
    why: "Programs guess passwords all day.",
    what: "Sign in with a key.",
    link: "/console/servers/n1",
    serverName: "web-1",
  }),
];

it("says what is not right, why, and what to do", async () => {
  const { container } = renderWithApi(<ConsoleAdvice canManage />, api(some()).transport);
  const list = await screen.findByRole("list", { name: "Advice" });
  expect(list).toHaveTextContent("Now");
  expect(list).toHaveTextContent("Files look harmful · the project shop");
  expect(list).toHaveTextContent("sites/a/public/x.php");
  expect(list).toHaveTextContent("SSH lets people in with a password · web-1");
  expect(screen.getByRole("link", { name: "Go there: Files look harmful" })).toHaveAttribute(
    "href",
    "/panel/projects/p1/security",
  );
  // What is about a project is put away in the project.
  expect(
    screen.queryByRole("button", { name: "Not for us: Files look harmful" }),
  ).not.toBeInTheDocument();
  await expectAccessible(container);
});

it("puts an entry away with a reason, and back", async () => {
  const a = api(some());
  renderWithApi(<ConsoleAdvice canManage />, a.transport);
  fireEvent.click(
    await screen.findByRole("button", { name: "Not for us: SSH lets people in with a password" }),
  );
  const dialog = await screen.findByRole("dialog");
  fireEvent.change(within(dialog).getByLabelText("Why (optional)"), {
    target: { value: "Behind a VPN." },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Put it away" }));
  expect(await screen.findByText(/Ada, .*: Behind a VPN\./)).toBeVisible();
  fireEvent.click(
    screen.getByRole("button", {
      name: "On the list again: SSH lets people in with a password",
    }),
  );
  await waitFor(() =>
    expect(a.asked).toEqual(["away ssh-passwords:n1 Behind a VPN.", "back ssh-passwords:n1"]),
  );
  await waitFor(() => expect(screen.queryByText("Put away")).not.toBeInTheDocument());
});

it("shows a project's people their own", async () => {
  const a = api(some());
  renderWithApi(<ProjectAdviceCard projectId="p1" canManage />, a.transport);
  const list = await screen.findByRole("list", { name: "Advice for the project" });
  expect(list).not.toHaveTextContent("the project shop");
  expect(list).not.toHaveTextContent("SSH");
  fireEvent.click(screen.getByRole("button", { name: "Not for us: Files look harmful" }));
  fireEvent.click(await screen.findByRole("button", { name: "Put it away" }));
  await waitFor(() => expect(a.asked).toEqual(["away p1 files:p1 "]));
  expect(await screen.findByText(/All that Innkeeper looks at in this project/)).toBeVisible();
});

it("lets those who may only read put nothing away", async () => {
  renderWithApi(<ProjectAdviceCard projectId="p1" canManage={false} />, api(some()).transport);
  await screen.findByRole("list", { name: "Advice for the project" });
  expect(screen.queryByRole("button")).not.toBeInTheDocument();
});

it("shows the most pressing on the first page", async () => {
  renderWithApi(<AdviceCard />, api(some()).transport);
  expect(await screen.findByRole("list", { name: "The most pressing advice" })).toHaveTextContent(
    "Files look harmful",
  );
  expect(screen.getByRole("link", { name: "What to do about all 2" })).toHaveAttribute(
    "href",
    "/console/advice",
  );
});

it("says when all is well", async () => {
  renderWithApi(<AdviceCard />, api([]).transport);
  expect(await screen.findByText("All that Innkeeper looks at is as it should be.")).toBeVisible();
});

it("shows the order that the AI found, and what it says", async () => {
  let explained: MessageInitShape<typeof ExplainedAdviceSchema> | undefined;
  let fails = true;
  const [first, second] = some();
  const transport = createRouterTransport(({ service }) => {
    service(AdviceService, { listAdvice: () => ({ advice: [first, second].filter((a) => !!a) }) });
    service(AiService, {
      getExplainedAdvice: () => ({ explained }),
      explainAdvice: () => {
        if (fails) throw new ConnectError("the budget is used up", Code.ResourceExhausted);
        explained = {
          summary: "Begin with the second.",
          model: "large",
          entries: [
            { adviceId: second?.id ?? "", why: "It keeps the first from coming back." },
            { adviceId: "gone", why: "Made up." },
          ],
        };
        return { explained };
      },
    });
  });
  const { container } = renderWithApi(<ConsoleAdvice canManage canExplain />, transport);
  const titles = () =>
    within(screen.getByRole("list", { name: "Advice" }))
      .getAllByRole("listitem")
      .map((li) => li.textContent ?? "")
      .filter((t) => t.includes(first?.title ?? "?") || t.includes(second?.title ?? "?"));
  fireEvent.click(await screen.findByRole("button", { name: "Explain, and put in order" }));
  expect(await screen.findByText(/the budget is used up/i)).toBeInTheDocument();
  expect(titles()[0]).toContain(first?.title);
  fails = false;
  fireEvent.click(screen.getByRole("button", { name: "Explain, and put in order" }));
  expect(await screen.findByText("Begin with the second.")).toBeInTheDocument();
  expect(titles()[0]).toContain(second?.title);
  expect(titles()[0]).toContain("Here: It keeps the first from coming back.");
  expect(screen.queryByText(/Made up/)).toBeNull();
  expect(screen.getByRole("button", { name: "Explain again" })).toBeInTheDocument();
  await expectAccessible(container);
});
