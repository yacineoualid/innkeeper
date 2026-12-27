// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AddTermsVersionRequest,
  type AgreeRequest,
  type CreateTermsRequest,
  CustomerSchema,
  DraftTermsResponseSchema,
  GetInstallationResponseSchema,
  ListAgreementsResponseSchema,
  ListTermsResponseSchema,
  ReadTermsVersionResponseSchema,
  type SetTermsRoleRequest,
  SetupService,
  type TermsForCustomer,
  TermsForCustomerSchema,
  TermsRole,
  TermsService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { CustomerTerms } from "./CustomerTerms.tsx";
import { OwnTerms, TermsAsked } from "./OwnTerms.tsx";
import { TermsList } from "./TermsList.tsx";
import { TermsText } from "./TermsText.tsx";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}));

const past = timestampFromMs(Date.UTC(2026, 0, 1));
const later = timestampFromMs(Date.UTC(2090, 1, 1));
const v1 = { id: "v1", number: 1, holdsFrom: past, asks: true, agreed: 2, createdBy: "Ada" };
const v2 = { id: "v2", number: 2, holdsFrom: later, asks: true };

type Calls = {
  create: CreateTermsRequest[];
  add: AddTermsVersionRequest[];
  retire: string[];
  role: SetTermsRoleRequest[];
};

function console_(calls: Calls) {
  return createRouterTransport(({ service }) => {
    service(TermsService, {
      listTerms: () =>
        create(ListTermsResponseSchema, {
          customers: 3,
          language: "en",
          terms: [
            {
              id: "t1",
              name: "Terms of service",
              role: TermsRole.TERMS,
              versions: [v2, { ...v1, language: "en", languages: ["de"] }],
            },
            {
              id: "t2",
              name: "Old rules",
              versions: [{ ...v1, id: "o1", asks: false }],
              role: TermsRole.OTHER,
              retiredAt: past,
            },
          ],
        }),
      createTerms: (req) => {
        calls.create.push(req);
        if (req.name === "Terms of service") {
          throw new ConnectError("another text has this name", Code.AlreadyExists);
        }
        return {};
      },
      addTermsVersion: (req) => {
        calls.add.push(req);
        return {};
      },
      setTermsRole: (req) => {
        calls.role.push(req);
        if (req.role === TermsRole.PRIVACY) {
          throw new ConnectError("you have a text for that, “Data”", Code.AlreadyExists);
        }
        return {};
      },
      draftTerms: () =>
        create(DraftTermsResponseSchema, {
          words: [
            { language: "en", name: "Withdrawal", body: "You have the right." },
            { language: "de", name: "Widerruf", body: "Sie haben das Recht." },
          ],
        }),
      retireTerms: (req) => {
        calls.retire.push(req.termsId);
        return {};
      },
      readTermsVersion: (req) =>
        create(ReadTermsVersionResponseSchema, {
          name: "Terms of service",
          number: 1,
          holdsFrom: past,
          body: `# About ${req.versionId}\n\nBe **kind**. See [this](https://evil.example/x).`,
        }),
    });
  });
}

const none = (): Calls => ({ create: [], add: [], retire: [], role: [] });

describe("TermsList", () => {
  it("shows the texts with their versions, and what each says", async () => {
    const { container } = renderWithApi(<TermsList canManage={false} />, console_(none()));
    const versions = await screen.findByRole("list", { name: "Versions of Terms of service" });
    const [second, first] = within(versions).getAllByRole("listitem");
    expect(second).toHaveTextContent("Version 2Later");
    expect(first).toHaveTextContent("2 of 3 customers agreed · by Ada");
    expect(screen.queryByRole("button", { name: /New version|Retire|Publish/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Read version 1 of Terms of service" }));
    const text = await screen.findByRole("group", { name: "Terms of service, version 1" });
    expect(text).toHaveTextContent("About v1");
    // Nothing in a text leads anywhere by itself.
    expect(within(text).queryByRole("link")).toBeNull();
    expect(text).toHaveTextContent("this (https://evil.example/x)");
    await expectAccessible(container);
  });

  it("publishes a new version from a day on, and retires a text", async () => {
    const calls = none();
    renderWithApi(<TermsList canManage />, console_(calls));
    fireEvent.click(await screen.findByRole("button", { name: "New version of Terms of service" }));
    const form = within(screen.getByRole("form", { name: "New version of Terms of service" }));
    fireEvent.change(form.getByLabelText("Text"), { target: { value: "Be kinder." } });
    fireEvent.change(form.getByLabelText("Holds from"), { target: { value: "2090-03-01" } });
    fireEvent.click(form.getByLabelText("Ask customers to agree"));
    fireEvent.click(form.getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(calls.add).toHaveLength(1));
    const sent = calls.add[0];
    expect(sent).toMatchObject({ termsId: "t1", version: { body: "Be kinder.", asks: false } });
    const from = sent?.version?.holdsFrom;
    expect(from && timestampDate(from).toISOString()).toBe("2090-03-01T00:00:00.000Z");

    fireEvent.click(await screen.findByRole("button", { name: "Retire Terms of service" }));
    expect(calls.retire).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Retire it" }));
    await waitFor(() => expect(calls.retire).toEqual(["t1"]));
  });

  it("adds a text, and keeps what was written when that fails", async () => {
    const calls = none();
    renderWithApi(<TermsList canManage />, console_(calls));
    await screen.findByRole("list", { name: "Your terms" });
    const form = within(screen.getByRole("form", { name: "New text" }));
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "Terms of service" } });
    fireEvent.change(form.getByLabelText("Text"), { target: { value: "Be kind." } });
    fireEvent.click(form.getByRole("button", { name: "Publish" }));
    expect(await form.findByText("Another text has this name.")).toBeVisible();
    expect(form.getByLabelText("Text")).toHaveValue("Be kind.");
    expect(calls.create[0]?.version?.asks).toBe(true);
    expect(calls.create[0]?.version?.holdsFrom).toBeUndefined();
  });
});

describe("what a text is, and in which languages", () => {
  it("shows both, and changes what a text is", async () => {
    const calls = none();
    renderWithApi(<TermsList canManage />, console_(calls));
    const versions = await screen.findByRole("list", { name: "Versions of Terms of service" });
    expect(versions).toHaveTextContent("by Ada · in English and German");
    fireEvent.click(screen.getByRole("button", { name: "What Terms of service is" }));
    const form = within(screen.getByRole("form", { name: "What Terms of service is" }));
    expect(form.getByLabelText("What it is")).toHaveValue(String(TermsRole.TERMS));
    fireEvent.change(form.getByLabelText("What it is"), {
      target: { value: String(TermsRole.PRIVACY) },
    });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByText("You have a text for that, “Data”.")).toBeVisible();
    fireEvent.change(form.getByLabelText("What it is"), {
      target: { value: String(TermsRole.DATA) },
    });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("form", { name: /What Terms/ })).toBeNull());
    expect(calls.role.map((r) => r.role)).toEqual([TermsRole.PRIVACY, TermsRole.DATA]);
    expect(calls.role[1]?.termsId).toBe("t1");
  });

  it("begins with the model text of the EU, in both languages", async () => {
    const calls = none();
    const { container } = renderWithApi(<TermsList canManage />, console_(calls));
    await screen.findByRole("list", { name: "Your terms" });
    const form = within(screen.getByRole("form", { name: "New text" }));
    // There are terms already: it offers what is missing.
    expect(form.getByLabelText("What it is")).toHaveValue(String(TermsRole.PRIVACY));
    expect(form.queryByRole("button", { name: /model text/ })).toBeNull();
    fireEvent.change(form.getByLabelText("What it is"), {
      target: { value: String(TermsRole.WITHDRAWAL) },
    });
    fireEvent.click(form.getByRole("button", { name: "Begin with the EU's model text" }));
    await waitFor(() => expect(form.getByLabelText("Name")).toHaveValue("Withdrawal"));
    expect(form.getByLabelText("Text")).toHaveValue("You have the right.");
    expect(form.getByLabelText("Name in German")).toBeVisible();
    expect(form.getByLabelText("Text in German")).toHaveValue("Sie haben das Recht.");
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(calls.create).toHaveLength(1));
    expect(calls.create[0]).toMatchObject({
      name: "Withdrawal",
      role: TermsRole.WITHDRAWAL,
      version: { words: [{ language: "de", name: "Widerruf", body: "Sie haben das Recht." }] },
    });
  });

  it("sends nothing in German if nobody wrote any", async () => {
    const calls = none();
    renderWithApi(<TermsList canManage />, console_(calls));
    fireEvent.click(await screen.findByRole("button", { name: "New version of Terms of service" }));
    const form = within(screen.getByRole("form", { name: "New version of Terms of service" }));
    fireEvent.change(form.getByLabelText("Text"), { target: { value: "Be kinder." } });
    fireEvent.click(form.getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(calls.add).toHaveLength(1));
    expect(calls.add[0]?.version?.words).toEqual([]);
  });
});

describe("TermsText", () => {
  it("is in the reader's language, and in the other one with a click", async () => {
    const transport = createRouterTransport(({ service }) => {
      service(TermsService, {
        readTermsVersion: () =>
          create(ReadTermsVersionResponseSchema, {
            name: "Terms of service",
            number: 1,
            language: "en",
            body: "Be kind.",
            words: [{ language: "de", name: "AGB", body: "Sei freundlich." }],
          }),
      });
    });
    const languages = vi.spyOn(navigator, "languages", "get").mockReturnValue(["de-AT", "en"]);
    const { container } = renderWithApi(<TermsText versionId="v1" />, transport);
    const german = await screen.findByRole("group", { name: "AGB, version 1" });
    expect(german).toHaveTextContent("Sei freundlich.");
    expect(within(german).getByText("Sei freundlich.").closest("[lang]")).toHaveAttribute(
      "lang",
      "de",
    );
    await expectAccessible(container);
    fireEvent.click(screen.getByLabelText("English"));
    expect(screen.getByRole("group", { name: "Terms of service, version 1" })).toHaveTextContent(
      "Be kind.",
    );
    languages.mockRestore();
  });
});

/** A customer's side: what holds for them, until they agreed. */
function panel(agreed: AgreeRequest[], refuse = false) {
  let terms: TermsForCustomer = create(TermsForCustomerSchema, {
    termsId: "t1",
    name: "Terms of service",
    holds: v1,
    asked: v1,
  });
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      getInstallation: () => create(GetInstallationResponseSchema, { features: ["commerce"] }),
    });
    service(TermsService, {
      listAgreements: () => create(ListAgreementsResponseSchema, { terms: [terms] }),
      readTermsVersion: () =>
        create(ReadTermsVersionResponseSchema, {
          name: "Terms of service",
          number: 1,
          body: "Be kind.",
        }),
      agree: (req) => {
        agreed.push(req);
        if (refuse) {
          throw new ConnectError("load the page again", Code.FailedPrecondition);
        }
        terms = create(TermsForCustomerSchema, {
          termsId: "t1",
          name: "Terms of service",
          holds: v1,
          agreement: {
            number: 1,
            by: "Anna",
            email: "anna@example.com",
            at: past,
            ip: "192.0.2.7",
          },
        });
        return {};
      },
    });
    signedIn(service, { permissions: ["billing.read"] });
  });
}

describe("OwnTerms", () => {
  it("shows what is asked for, and has them agree", async () => {
    const agreed: AgreeRequest[] = [];
    const { container } = renderWithApi(<OwnTerms customerId="c1" />, panel(agreed));
    const button = await screen.findByRole("button", {
      name: "I agree to Terms of service, version 1",
    });
    expect(await screen.findByText("Be kind.")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(button);
    expect(await screen.findByText(/^Anna agreed to version 1 on/)).toBeVisible();
    expect(agreed[0]).toMatchObject({ customerId: "c1", versionIds: ["v1"] });
    expect(screen.queryByRole("button", { name: /I agree/ })).toBeNull();
    expect(
      screen.getByRole("button", { name: "Read version 1 of Terms of service" }),
    ).toBeVisible();
  });

  it("says why it could not be noted", async () => {
    renderWithApi(<OwnTerms customerId="c1" />, panel([], true));
    fireEvent.click(await screen.findByRole("button", { name: /^I agree/ }));
    expect(await screen.findByText("Load the page again.")).toBeVisible();
    expect(screen.queryByText(/agreed to version/)).toBeNull();
  });
});

describe("TermsAsked", () => {
  it("leads to what there is to agree to", async () => {
    renderWithApi(<TermsAsked customerId="c1" name="Annas Bakery" />, panel([]));
    expect(await screen.findByText(/agree to for Annas Bakery: Terms of service\./)).toBeVisible();
    expect(screen.getByRole("link", { name: "Read" })).toHaveAttribute("href", "/panel/products");
  });
});

describe("CustomerTerms", () => {
  it("shows the staff who agreed, when and from where, or that nobody did", async () => {
    const customer = create(CustomerSchema, { id: "c1", name: "Annas Bakery" });
    const transport = panel([]);
    const first = renderWithApi(<CustomerTerms customer={customer} />, transport);
    expect(await screen.findByText(/they are asked, and did not agree yet/)).toBeVisible();
    first.unmount();
    const own = renderWithApi(<OwnTerms customerId="c1" />, transport);
    fireEvent.click(await screen.findByRole("button", { name: /^I agree/ }));
    await screen.findByText(/^Anna agreed/);
    own.unmount();
    renderWithApi(<CustomerTerms customer={customer} />, transport);
    expect(
      await screen.findByText(
        /^Anna \(anna@example.com\) agreed to version 1 on .*, from 192.0.2.7\.$/,
      ),
    ).toBeVisible();
  });
});
