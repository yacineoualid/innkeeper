// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ReadReportPageResponseSchema,
  ReportKind,
  ReportPageService,
  type SendReportRequest,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ReportContactList, ReportForm } from "./ReportForm.tsx";
import { ReportLink } from "./ReportLink.tsx";
import { expectAccessible, renderWithApi } from "./test-utils.tsx";

function server({ offered = true, language = "de", emailed = true, fails = false } = {}) {
  const sent: SendReportRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(ReportPageService, {
      readReportPage: () => ({ offered, host: "Ada Hosting", language }),
      sendReport: (req) => {
        sent.push(req);
        if (fails) throw new ConnectError("many reports came in", Code.ResourceExhausted);
        return {
          number: "R-7KQM-X2PD",
          receivedAt: timestampFromMs(0),
          text: "What I wrote",
          emailed,
        };
      },
    });
  });
  return { sent, transport };
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const click = (role: "button" | "radio" | "checkbox", name: string | RegExp) =>
  fireEvent.click(screen.getByRole(role, { name }));

describe("ReportForm", () => {
  it("takes a report, and says what comes next", async () => {
    const { sent, transport } = server();
    const { container } = renderWithApi(
      <ReportForm language="en" usa={false} address="https://bad.example/bank" />,
      transport,
    );
    await screen.findByRole("form");
    await expectAccessible(container);
    expect(screen.getByLabelText("Where is it?")).toHaveValue("https://bad.example/bank");
    click("button", "Send the report");
    expect(screen.getByText("Choose what it is.")).toBeVisible();
    expect(screen.getByLabelText("What is wrong with it?")).toBeInvalid();
    expect(screen.getByRole("checkbox", { name: /right and complete/ })).toBeInvalid();
    expect(sent).toHaveLength(0);

    click("radio", "A false page");
    type("Where is it?", "https://bad.example/bank\n\n  bad.example/login ");
    type("What is wrong with it?", "It looks like my bank.");
    type("Your email address", "rita@example.org");
    click("checkbox", /right and complete/);
    click("button", "Send the report");
    expect(await screen.findByText(/Its number is R-7KQM-X2PD/)).toBeVisible();
    expect(screen.getByText(/write to rita@example\.org what we decide/)).toBeVisible();
    expect(screen.getByText("What I wrote")).toBeVisible();
    expect(sent[0]).toMatchObject({
      kind: ReportKind.FALSE_PAGE,
      addresses: ["https://bad.example/bank", "bad.example/login"],
      email: "rita@example.org",
      believes: true,
      language: "en",
    });
    expect(sent[0]?.copyright).toBeUndefined();

    // Whoever has another one does not have to say again who they are, but has to confirm it.
    click("button", "Report something else");
    expect(screen.getByLabelText("Your email address")).toHaveValue("rita@example.org");
    expect(screen.getByLabelText("Where is it?")).toHaveValue("");
    expect(screen.getByRole("checkbox", { name: /right and complete/ })).not.toBeChecked();
  });

  it("needs no name, and asks people not to send pictures of abuse", async () => {
    const { sent, transport } = server({ emailed: false });
    renderWithApi(<ReportForm language="de" usa={false} />, transport);
    await screen.findByRole("form");
    expect(screen.queryByText(/Beschwerdestelle/)).toBeNull();
    click("radio", "Sexueller Missbrauch von Kindern");
    expect(screen.getByText(/Bitte kopieren oder verschicken Sie nicht/)).toBeVisible();
    type("Wo ist es?", "https://bad.example/");
    type("Was stimmt damit nicht?", "Dort sind Bilder.");
    click("checkbox", /richtig und vollständig/);
    click("button", "Meldung absenden");
    expect(await screen.findByText(/Das haben Sie geschickt/)).toBeVisible();
    expect(sent[0]).toMatchObject({ name: "", email: "", language: "de" });
  });

  it("asks in the USA for what the law there wants about copyright", async () => {
    const { sent, transport } = server();
    renderWithApi(<ReportForm language="en" usa />, transport);
    await screen.findByRole("form");
    expect(screen.queryByLabelText("Which work is it?")).toBeNull();
    click("radio", "Somebody else’s work");
    type("Where is it?", "https://bad.example/");
    type("What is wrong with it?", "It is my picture.");
    click("checkbox", /right and complete/);
    click("button", "Send the report");
    for (const label of [
      "Which work is it?",
      "Your address",
      "Your telephone number",
      "Your email address",
      "Your full name, as your signature",
    ]) {
      expect(screen.getByLabelText(label), label).toBeInvalid();
    }
    expect(sent).toHaveLength(0);
    type("Which work is it?", "Tulips");
    type("Your address", "2 Main St");
    type("Your telephone number", "+1 217 555 0101");
    type("Your email address", "rita@example.org");
    type("Your full name, as your signature", "Rita Example");
    click("checkbox", /in good faith/);
    click("checkbox", /penalty of perjury/);
    click("button", "Send the report");
    await screen.findByText(/Your report has arrived/);
    expect(sent[0]?.copyright).toMatchObject({
      work: "Tulips",
      address: "2 Main St",
      notAllowed: true,
      mayAct: true,
      signature: "Rita Example",
    });
  });

  it("keeps what was written if it does not work", async () => {
    const { transport } = server({ fails: true });
    renderWithApi(<ReportForm language="en" usa={false} />, transport);
    await screen.findByRole("form");
    click("radio", "Something else");
    type("Where is it?", "https://bad.example/");
    type("What is wrong with it?", "It is wrong somehow.");
    click("checkbox", /right and complete/);
    click("button", "Send the report");
    expect(await screen.findByText(/many reports came in/i)).toBeVisible();
    expect(screen.getByLabelText("What is wrong with it?")).toHaveValue("It is wrong somehow.");
  });
});

describe("ReportContactList", () => {
  it("says where authorities and customers write to, and in which languages", async () => {
    const page = create(ReadReportPageResponseSchema, {
      offered: true,
      contacts: {
        customersEmail: "help@ada.example",
        authoritiesEmail: "law@ada.example",
        authoritiesLanguages: ["de", "en"],
        copyrightAgent: {
          name: "Grace Agent",
          address: ["1 Main St", "Springfield"],
          phone: "+1 217 555 0100",
          email: "dmca@ada.example",
        },
      },
    });
    const { container } = renderWithApi(
      <ReportContactList page={page} language="en" />,
      server().transport,
    );
    await screen.findByRole("region", { name: "Other ways to reach us" });
    await expectAccessible(container);
    expect(screen.getByRole("link", { name: "help@ada.example" })).toBeVisible();
    expect(container).toHaveTextContent("law@ada.example, in German and English");
    expect(container).toHaveTextContent(/Grace Agent\s*1 Main St\s*Springfield\s*\+1 217 555 0100/);
  });
});

describe("ReportLink", () => {
  it("is there where others have something on the server", async () => {
    renderWithApi(<ReportLink />, server().transport);
    expect(await screen.findByRole("link", { name: "Etwas melden" })).toHaveAttribute(
      "href",
      "/report",
    );
  });
  it("is not there on a server of one's own", async () => {
    const { container } = renderWithApi(<ReportLink />, server({ offered: false }).transport);
    await new Promise((done) => setTimeout(done, 50));
    expect(container).toBeEmptyDOMElement();
  });
});
