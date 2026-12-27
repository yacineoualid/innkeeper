// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type DecideReportRequest,
  ReportKind,
  ReportOutcome,
  type ReportSchema,
  ReportService,
  type SaveReportContactsRequest,
  SuspensionFound,
  SuspensionGround,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ReportContacts } from "./ReportContacts.tsx";
import { Reports } from "./Reports.tsx";

const tulips = {
  id: "p1",
  name: "tulips",
  customerId: "c1",
  customerName: "Anna",
  customerNewUntil: timestampFromDate(new Date(Date.now() + 86_400_000)),
  otherReports: 3,
  ledToSuspension: 1,
  waiting: 2,
};
const report = {
  id: "r1",
  number: "R-7KQM-X2PD",
  receivedAt: timestampFromDate(new Date("2027-01-04T10:00:00Z")),
  kind: ReportKind.FALSE_PAGE,
  addresses: ["https://tulips.example/bank", "https://elsewhere.example/"],
  notHere: ["https://elsewhere.example/"],
  why: "It looks like my bank.",
  name: "Rita",
  email: "rita@example.org",
  language: "de",
  projects: [tulips],
} satisfies MessageInitShape<typeof ReportSchema>;

function render(
  reports: MessageInitShape<typeof ReportSchema>[],
  { emails = true, fails = false, page = <Reports /> } = {},
) {
  const decided: DecideReportRequest[] = [];
  const saved: SaveReportContactsRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner" });
    service(ReportService, {
      listReports: (req) => ({
        reports: reports.filter((r) => !!r.outcome === req.decided),
        waiting: reports.filter((r) => !r.outcome).length,
        emails,
      }),
      decideReport: (req) => {
        decided.push(req);
        if (fails) throw new ConnectError("somebody has decided", Code.FailedPrecondition);
        return { decided: 1, told: true, ownersTold: true };
      },
      readReportContacts: () => ({
        url: "https://panel.example.com/report",
        contacts: saved.at(-1)?.contacts ?? { authoritiesLanguages: ["de"] },
        shown: { customersEmail: "hello@ada.example", authoritiesLanguages: ["de"] },
      }),
      saveReportContacts: (req) => {
        saved.push(req);
        return {};
      },
    });
  });
  renderWithApi(<StepUpProvider>{page}</StepUpProvider>, transport);
  return { decided, saved };
}

const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));

describe("Reports", () => {
  it("shows what was reported, whose it is, and no link to it", async () => {
    render([report]);
    expect(await screen.findByText("R-7KQM-X2PD")).toBeVisible();
    await expectAccessible();
    expect(screen.getByText("https://tulips.example/bank")).toBeVisible();
    expect(screen.queryByRole("link", { name: /tulips\.example/ })).toBeNull();
    expect(screen.getByText("(nobody’s here)", { exact: false })).toBeVisible();
    expect(screen.getByRole("link", { name: "tulips" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Anna" })).toBeVisible();
    expect(screen.getByText("New customer")).toBeVisible();
    expect(screen.getByText(/3 other reports, of which 1 ended with a suspension/)).toBeVisible();
    expect(screen.queryByText(/relay for emails/)).toBeNull();
  });

  it("suspends in the same step, with all that the law wants, and answers the others too", async () => {
    const { decided } = render([report]);
    await screen.findByText("R-7KQM-X2PD");
    click("Suspend… (R-7KQM-X2PD)");
    const form = within(screen.getByRole("form", { name: "Decide about R-7KQM-X2PD" }));
    await expectAccessible();
    // What was reported as a false page is most often against the law, and known from the report.
    expect(form.getByRole("radio", { name: "It is against the law" })).toBeChecked();
    expect(form.getByRole("radio", { name: "Somebody reported it" })).toBeChecked();
    fireEvent.click(form.getByRole("button", { name: "Suspend, and answer" }));
    expect(form.getByLabelText("Which law")).toBeInvalid();
    expect(form.getByLabelText("What happened")).toBeInvalid();
    expect(decided).toHaveLength(0);
    const type = (label: string, value: string) =>
      fireEvent.change(form.getByLabelText(label), { target: { value } });
    type("Which law", "§ 263a StGB");
    type("Why it applies", "It cheats.");
    type("What happened", "A page asks for passwords.");
    type("Something to add for whoever sent it", "Danke.");
    expect(form.getByText(/in German: that is what they read/)).toBeVisible();
    fireEvent.click(form.getByRole("button", { name: "Suspend, and answer" }));
    await waitFor(() => expect(decided).toHaveLength(1));
    expect(decided[0]).toMatchObject({
      id: "r1",
      outcome: ReportOutcome.SUSPENDED,
      suspendProjectIds: ["p1"],
      reason: "A page asks for passwords.",
      note: "Danke.",
      othersToo: true,
      grounds: { ground: SuspensionGround.LAW, found: SuspensionFound.REPORTED },
    });
  });

  it("never says that there is nothing to do about others that nobody looked at", async () => {
    const { decided } = render([{ ...report, email: "", name: "" }], { fails: true });
    expect(await screen.findByText("Somebody who did not say their name")).toBeVisible();
    click("Nothing to do… (R-7KQM-X2PD)");
    expect(screen.queryByRole("checkbox", { name: /The same for/ })).toBeNull();
    expect(screen.getByText(/nobody gets an answer/)).toBeVisible();
    click("There is nothing to do");
    expect(await screen.findByText("Somebody has decided.")).toBeVisible();
    expect(decided[0]).toMatchObject({ outcome: ReportOutcome.NOTHING, othersToo: false });
    expect(decided[0]?.grounds).toBeUndefined();
  });

  it("answers for a project that is suspended already, and has no such button without a project", async () => {
    const { decided } = render([
      { ...report, projects: [{ ...tulips, suspended: true, waiting: 0 }] },
      { ...report, id: "r2", number: "R-2", kind: ReportKind.CHILD_ABUSE, projects: [] },
    ]);
    await screen.findByText("R-2");
    expect(screen.getByText("Do not copy or send around what is there")).toBeVisible();
    expect(screen.getByRole("button", { name: "Nothing to do… (R-2)" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Suspend… (R-2)" })).toBeNull();
    click("It is suspended… (R-7KQM-X2PD)");
    expect(screen.queryByLabelText("Which law")).toBeNull();
    click("Answer that it is");
    await waitFor(() => expect(decided).toHaveLength(1));
    expect(decided[0]).toMatchObject({ outcome: ReportOutcome.SUSPENDED, suspendProjectIds: [] });
  });

  it("lets one choose of several projects, and suspends none by itself", async () => {
    const { decided } = render([
      { ...report, projects: [tulips, { ...tulips, id: "p2", name: "roses", waiting: 0 }] },
    ]);
    await screen.findByText("R-7KQM-X2PD");
    click("Suspend… (R-7KQM-X2PD)");
    click("Suspend, and answer");
    expect(screen.getByText("Choose at least one.")).toBeVisible();
    expect(screen.queryByLabelText("Which law")).toBeNull();
    fireEvent.click(screen.getByRole("checkbox", { name: "roses of Anna" }));
    expect(screen.getByLabelText("Which law")).toBeVisible();
    click("Cancel");
    click("Dealt with otherwise… (R-7KQM-X2PD)");
    // The other reports can be about something else in it.
    expect(screen.getByRole("checkbox", { name: /The same for the 2/ })).not.toBeChecked();
    click("It is dealt with");
    await waitFor(() => expect(decided).toHaveLength(1));
    expect(decided[0]).toMatchObject({ outcome: ReportOutcome.DEALT_WITH, othersToo: false });
  });

  it("shows those with a decision, and that nobody hears of any without a relay", async () => {
    render(
      [
        {
          ...report,
          outcome: ReportOutcome.DEALT_WITH,
          decidedBy: "Olive",
          decidedAt: timestampFromDate(new Date("2027-01-05T10:00:00Z")),
          note: "It is gone.",
        },
      ],
      { emails: false },
    );
    expect(await screen.findByText("Nothing waits for you")).toBeVisible();
    expect(screen.getByText(/nobody hears of a report or of a decision/)).toBeVisible();
    fireEvent.click(screen.getByRole("radio", { name: "Decided" }));
    expect(await screen.findByText("Dealt with otherwise")).toBeVisible();
    expect(screen.getByText(/by Olive/)).toBeVisible();
    expect(screen.getByText("It is gone.")).toBeVisible();
    expect(screen.queryByRole("button", { name: /Nothing to do/ })).toBeNull();
  });
});

describe("ReportContacts", () => {
  it("saves them, and says what the page has without", async () => {
    const { saved } = render([], { page: <ReportContacts canChange /> });
    expect(await screen.findByText(/Without one, it is hello@ada\.example/)).toBeVisible();
    await expectAccessible();
    const type = (label: string, value: string) =>
      fireEvent.change(screen.getByLabelText(label), { target: { value } });
    type("Email address for the authorities", "law@ada.example");
    type("Languages for the authorities", "de, en;fr");
    expect(screen.queryByLabelText("The agent’s name")).toBeNull();
    fireEvent.click(screen.getByRole("checkbox", { name: /Copyright Office of the USA/ }));
    type("The agent’s name", "Grace");
    type("The agent’s address", "1 Main St\nSpringfield");
    click("Save");
    expect(await screen.findByText("Saved.")).toBeVisible();
    // Also once the page has read again what is there now.
    await new Promise((done) => setTimeout(done, 100));
    expect(screen.getByText("Saved.")).toBeVisible();
    expect(saved[0]?.contacts).toMatchObject({
      authoritiesEmail: "law@ada.example",
      authoritiesLanguages: ["de", "en", "fr"],
      copyrightAgent: { name: "Grace", address: ["1 Main St", "Springfield"] },
    });
  });

  it("only shows the page to who may not change the settings", async () => {
    render([], { page: <ReportContacts canChange={false} /> });
    expect(await screen.findByDisplayValue("https://panel.example.com/report")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  });
});
