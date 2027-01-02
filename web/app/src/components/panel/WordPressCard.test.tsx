// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ReadWordPressJobResponseSchema,
  ReadWordPressResponseSchema,
  SignInToWordPressResponseSchema,
  SiteKind,
  SiteSchema,
  SiteState,
  WordPressHoleGrade,
  WordPressHoleUse,
  WordPressHoleUser,
  WordPressJobKind,
  WordPressJobState,
  WordPressSchema,
  WordPressService,
  WordPressTriedKind,
  WordPressTriedState,
  WordPressTryOutcome,
  type WordPressTrySchema,
  WordPressTryState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { WordPressCard } from "./WordPressCard.tsx";

const site = create(SiteSchema, {
  id: "s1",
  name: "blog",
  kind: SiteKind.PHP,
  state: SiteState.READY,
});

const wordpress = {
  version: "7.1",
  newVersion: "7.2",
  home: "https://example.com",
  plugins: [{ name: "akismet", title: "Akismet", version: "1", newVersion: "2", active: true }],
  administrators: [{ login: "ada", displayName: "Ada Lovelace" }, { login: "bob" }],
};

type Read = MessageInitShape<typeof ReadWordPressResponseSchema>;
type Job = MessageInitShape<typeof ReadWordPressJobResponseSchema>;

/** A server whose answers a test can change, with what it was asked. */
function server(read: Read | (() => Read), job: Job | (() => Job) = {}) {
  const asked: unknown[][] = [];
  const now = <T,>(v: T | (() => T)) => (v instanceof Function ? v() : v);
  const transport = createRouterTransport(({ service }) => {
    service(WordPressService, {
      readWordPress: (req) => {
        asked.push(["read", req.refresh]);
        return create(ReadWordPressResponseSchema, now(read));
      },
      readWordPressJob: () => create(ReadWordPressJobResponseSchema, now(job)),
      signInToWordPress: (req) => {
        asked.push(["sign in", req.login]);
        return create(SignInToWordPressResponseSchema, {
          url: "https://example.com/.innkeeper/login",
          ticket: "T",
        });
      },
      updateWordPress: (req) => {
        asked.push(["update", req.core, req.plugins, req.themes, req.translations]);
        return {};
      },
      undoWordPressUpdate: (req) => {
        asked.push(["undo", req.siteId]);
        return {};
      },
      moveWordPress: (req) => {
        asked.push(["move", req.to]);
        return {};
      },
    });
  });
  return { asked, transport };
}

const card = () => screen.findByRole("region", { name: "WordPress of blog" });

afterEach(() => vi.restoreAllMocks());

describe("WordPressCard", () => {
  it("shows nothing for a site without WordPress", async () => {
    const { asked, transport } = server({});
    const { container } = renderWithApi(<WordPressCard site={site} canManage />, transport);
    await screen.findByText("Asking the site for its WordPress…");
    await waitFor(() => expect(container).toBeEmptyDOMElement());
    expect(asked).toEqual([["read", false]]);
  });

  it("waits for what the server installs first", async () => {
    let ready = false;
    const { transport } = server(() => (ready ? { wordpress } : { preparing: true }));
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    await screen.findByText(/gets ready to look after WordPress/);
    ready = true;
    await screen.findByRole("heading", { name: /^2 updates are there/ }, { timeout: 5_000 });
  }, 10_000);

  it("asks again while the server reads other sites", async () => {
    let busy = 2;
    const { transport } = server(() => {
      if (busy-- > 0) throw new ConnectError("wait", Code.ResourceExhausted);
      return { wordpress };
    });
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    await screen.findByRole("heading", { name: /^2 updates are there/ }, { timeout: 8_000 });
  }, 12_000);

  it("says why it cannot be read, and tries again", async () => {
    let fail = true;
    const { transport } = server(
      () => ({ wordpress }),
      () => {
        if (fail) throw new ConnectError("the project's server is not connected", Code.NotFound);
        return {};
      },
    );
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    await screen.findByText(/WordPress could not be read. The project's server is not connected/);
    fail = false;
    fireEvent.click(
      screen.getByRole("button", { name: "Try again to read the WordPress of blog" }),
    );
    await screen.findByRole("heading", { name: /^2 updates are there/ });
  });

  it("shows the version and the updates, and only that without the permission", async () => {
    const { transport } = server({ wordpress }, { copyMadeAt: timestampFromDate(new Date()) });
    const { container } = renderWithApi(<WordPressCard site={site} canManage={false} />, transport);
    const region = within(await card());
    region.getByRole("heading", { name: "2 updates are there" });
    expect(region.queryAllByRole("button").map((b) => b.textContent)).toEqual([
      "Check for updates",
    ]);
    await expectAccessible(container);
  });

  it("shows what the site says as text, and that its code does not run", async () => {
    const { transport } = server({
      wordpress: { version: "7.1", error: "PHP Parse error in <b>x.php</b>" },
    });
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const region = within(await card());
    expect(region.getByRole("alert")).toHaveTextContent("PHP Parse error in <b>x.php</b>");
    expect(region.queryByText(/up to date/)).toBeNull();
    expect(region.queryByRole("button", { name: /^Sign in/ })).toBeNull();
  });

  it("updates what was chosen, and shows how it does", async () => {
    let job: Job = {};
    let read: Read = { wordpress };
    const { asked, transport } = server(
      () => read,
      () => job,
    );
    const { container } = renderWithApi(<WordPressCard site={site} canManage />, transport);
    const region = within(await card());
    region.getByText(/It is WordPress 7\.1\./);
    expect(region.getByRole("button", { name: "Update all of blog" })).toBeEnabled();
    fireEvent.click(region.getByRole("button", { name: "Only some of them: updates of blog" }));
    fireEvent.click(region.getByRole("checkbox", { name: "WordPress" }));
    job = {
      job: {
        kind: WordPressJobKind.UPDATE,
        state: WordPressJobState.RUNNING,
        lines: ["Updating plugins."],
      },
    };
    const update = region.getByRole("button", { name: /^Update .* of blog$/ });
    expect(update).toHaveTextContent("Update 1 chosen");
    fireEvent.click(update);
    await region.findByText("Updating");
    expect(asked).toContainEqual(["update", false, ["akismet"], [], false]);
    region.getByText("Updating plugins.");
    expect(region.queryByRole("button", { name: /^Sign in/ })).toBeNull();
    expect(region.getByRole("button", { name: "Check for updates of blog" })).toBeDisabled();
    await expectAccessible(container);

    // Its end brings the new versions, and a way back.
    job = {
      job: { kind: WordPressJobKind.UPDATE, state: WordPressJobState.SUCCEEDED },
      copyMadeAt: timestampFromDate(new Date()),
    };
    read = { wordpress: { ...wordpress, newVersion: "", plugins: [] } };
    await region.findByText("The update is done, and the site works.", {}, { timeout: 5_000 });
    await region.findByRole("heading", { name: "WordPress 7.1 is up to date" });
    fireEvent.click(
      region.getByRole("button", { name: "Undo the last change to the WordPress of blog" }),
    );
    const dialog = within(await screen.findByRole("dialog", { name: "Put blog back as it was?" }));
    dialog.getByText(/is lost, such as posts, comments and orders/);
    expect(asked).not.toContainEqual(["undo", "s1"]);
    fireEvent.click(dialog.getByRole("button", { name: "Put it back" }));
    await waitFor(() => expect(asked).toContainEqual(["undo", "s1"]));
  }, 12_000);

  it("says that an update broke the site", async () => {
    const { transport } = server(
      { wordpress },
      {
        job: {
          kind: WordPressJobKind.UPDATE,
          state: WordPressJobState.PUT_BACK,
          endedAt: timestampFromDate(new Date()),
          message: "The site answered 500 Internal Server Error.",
        },
        copyMadeAt: timestampFromDate(new Date()),
      },
    );
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const region = within(await card());
    region.getByText("The update broke the site, so it is back as it was");
    region.getByText("The site answered 500 Internal Server Error.");
    expect(region.queryByRole("button", { name: /^Undo/ })).toBeNull();
  });

  it("asks WordPress.org again when told to", async () => {
    let read: Read = { wordpress };
    const { asked, transport } = server(() => read);
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const region = within(await card());
    read = { wordpress: { ...wordpress, translations: true } };
    fireEvent.click(region.getByRole("button", { name: "Check for updates of blog" }));
    await region.findByText("3 updates are there");
    expect(asked).toEqual([
      ["read", false],
      ["read", true],
    ]);
  });

  it("moves WordPress to the site's address", async () => {
    const { asked, transport } = server({
      wordpress: { ...wordpress, home: "https://old.example", moveTo: "https://example.com" },
    });
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const region = within(await card());
    region.getByText("WordPress lives at https://old.example");
    fireEvent.click(region.getByRole("button", { name: "Move it to example.com" }));
    await waitFor(() => expect(asked).toContainEqual(["move", "https://example.com"]));
  });

  it("signs in as the administrator that was chosen, in a new tab", async () => {
    const tab = { opener: window, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    const { asked, transport } = server({ wordpress });
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const region = within(await card());
    fireEvent.change(region.getByRole("combobox", { name: "Sign in as" }), {
      target: { value: "bob" },
    });
    region.getByRole("option", { name: "Ada Lovelace (ada)" });
    fireEvent.click(region.getByRole("button", { name: /^Sign in( as \S+)? to blog$/ }));
    await waitFor(() => expect(tab.location.href).toBe("https://example.com/.innkeeper/login#T"));
    expect(tab.opener).toBeNull();
    expect(asked).toContainEqual(["sign in", "bob"]);

    // A browser that blocks the tab gets a link.
    vi.spyOn(window, "open").mockReturnValue(null);
    fireEvent.click(region.getByRole("button", { name: /^Sign in( as \S+)? to blog$/ }));
    expect(await region.findByRole("link", { name: "sign in here" })).toHaveAttribute(
      "href",
      "https://example.com/.innkeeper/login#T",
    );
  });

  it("tries updates on a copy first, and says what stayed out", async () => {
    const asked: unknown[][] = [];
    let last: MessageInitShape<typeof WordPressTrySchema> | undefined;
    const transport = createRouterTransport(({ service }) => {
      service(WordPressService, {
        readWordPress: () => create(ReadWordPressResponseSchema, { wordpress }),
        readWordPressJob: () => ({}),
        readWordPressTry: () => ({ last, care: {} }),
        tryWordPressUpdates: (r) => {
          asked.push(["try", r.core, r.plugins]);
          last = { state: WordPressTryState.TRYING, message: "Trying Akismet 2." };
          return {};
        },
        stopWordPressTry: () => {
          asked.push(["stop"]);
          last = {
            state: WordPressTryState.ENDED,
            outcome: WordPressTryOutcome.HELD,
            endedAt: timestampFromDate(new Date()),
            updates: [
              {
                kind: WordPressTriedKind.PLUGIN,
                name: "akismet",
                title: "Akismet",
                to: "2",
                state: WordPressTriedState.FAILED,
                problem: "There is not enough room.",
              },
            ],
          };
          return {};
        },
        updateWordPress: (r) => {
          asked.push(["update", r.core, r.plugins]);
          return {};
        },
      });
    });
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const it = within(await card());
    fireEvent.click(await it.findByRole("button", { name: "Update all of blog" }));
    expect(await it.findByText("Trying Akismet 2.")).toBeVisible();
    expect(it.queryByRole("button", { name: /^Update/ })).toBeNull();
    await expectAccessible();
    fireEvent.click(it.getByRole("button", { name: "Stop trying updates of blog" }));
    expect(await it.findByText("There is not enough room.")).toBeVisible();
    // What stayed out is not chosen again by itself.
    expect(it.getByRole("checkbox", { name: "Akismet (plugin)" })).not.toBeChecked();
    fireEvent.click(it.getByRole("button", { name: "Update without trying: blog" }));
    fireEvent.click(await screen.findByRole("button", { name: "Update now" }));
    await waitFor(() =>
      expect(asked).toEqual([["try", true, ["akismet"]], ["stop"], ["update", true, []]]),
    );
  });

  it("closes a hole with its update alone, and turns off what no update closes", async () => {
    const asked: unknown[][] = [];
    const holes = (who: WordPressHoleUser, grade: WordPressHoleGrade, updateCloses: boolean) => ({
      grade,
      updateCloses,
      holes: [{ cve: "CVE-2026-1", grade, who, what: WordPressHoleUse.DATABASE, points: 7.5 }],
    });
    const { ANYONE, WRITER } = WordPressHoleUser;
    const { NOW, SOON } = WordPressHoleGrade;
    const wp = create(WordPressSchema, {
      version: "7.1",
      newVersion: "7.2",
      holesKnownAt: timestampFromDate(new Date()),
      plugins: [
        {
          name: "forms",
          title: "Forms",
          version: "1",
          newVersion: "2",
          active: true,
          holes: holes(ANYONE, NOW, true),
        },
        {
          name: "slides",
          title: "Slides",
          version: "3",
          active: true,
          holes: holes(WRITER, SOON, false),
        },
      ],
    });
    const transport = createRouterTransport(({ service }) => {
      service(WordPressService, {
        readWordPress: () => ({ wordpress: wp }),
        readWordPressJob: () => ({}),
        readWordPressTry: () => ({ care: {} }),
        tryWordPressUpdates: (r) => {
          asked.push(["try", r.core, r.plugins]);
          return {};
        },
        turnOffWordPressPlugins: (r) => {
          asked.push(["off", r.plugins]);
          return {};
        },
      });
    });
    renderWithApi(<WordPressCard site={site} canManage />, transport);
    const it = within(await card());
    expect(await it.findByText("Forms 1 has a hole that anybody can use")).toBeVisible();
    expect(it.getByText("Anybody can read the database. Version 2 closes it.")).toBeVisible();
    await expectAccessible();
    fireEvent.click(it.getByRole("button", { name: "Close it: Forms on blog" }));
    await waitFor(() => expect(asked).toEqual([["try", false, ["forms"]]]));
    fireEvent.click(it.getByText("A known hole in Slides"));
    fireEvent.click(it.getByRole("button", { name: "Turn it off: Slides on blog" }));
    fireEvent.click(await screen.findByRole("button", { name: "Turn it off" }));
    await waitFor(() => expect(asked).toContainEqual(["off", ["slides"]]));
  });
});
