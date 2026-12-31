// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  OpenTerminalResponseSchema,
  ResizeTerminalResponseSchema,
  type SendTerminalInputRequest,
  SendTerminalInputResponseSchema,
  TerminalService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { TerminalCard } from "./Terminal.tsx";

// xterm.js draws with a canvas and measures fonts, which jsdom cannot: a
// stand-in records what it was given.
const xterm = vi.hoisted(() => {
  class FakeTerminal {
    cols = 80;
    rows = 24;
    written: string[] = [];
    typed?: (d: string) => void;
    disposed = false;
    constructor() {
      xterm.instances.push(this);
    }
    addons: unknown[] = [];
    loadAddon(a: unknown) {
      this.addons.push(a);
    }
    open() {}
    focus() {}
    onData(cb: (d: string) => void) {
      this.typed = cb;
      return { dispose() {} };
    }
    onResize() {
      return { dispose() {} };
    }
    write(d: Uint8Array) {
      this.written.push(new TextDecoder().decode(d));
    }
    dispose() {
      this.disposed = true;
    }
  }
  return { instances: [] as InstanceType<typeof FakeTerminal>[], FakeTerminal };
});
vi.mock("@xterm/xterm", () => ({ Terminal: xterm.FakeTerminal }));
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class FitAddon {
    fit() {}
  },
}));

function api(calls: { input: SendTerminalInputRequest[] }, end: Promise<void>, refuse = false) {
  return createRouterTransport(({ service }) => {
    service(TerminalService, {
      async *openTerminal(req) {
        if (refuse)
          throw new ConnectError(
            "you have 4 terminals open; close one first",
            Code.ResourceExhausted,
          );
        expect(req.projectId).toBe("a1");
        yield create(OpenTerminalResponseSchema, { sessionId: "s1" });
        yield create(OpenTerminalResponseSchema, {
          data: new TextEncoder().encode("alice@host:~$ "),
        });
        await end;
        yield create(OpenTerminalResponseSchema, { ended: true, reason: "the shell exited" });
      },
      sendTerminalInput: (req) => {
        calls.input.push(req);
        return create(SendTerminalInputResponseSchema, {});
      },
      resizeTerminal: () => create(ResizeTerminalResponseSchema, {}),
    });
  });
}

describe("TerminalCard", () => {
  it("shows nothing to readers", () => {
    const calls = { input: [] };
    renderWithApi(
      <TerminalCard projectId="a1" canManage={false} />,
      api(calls, new Promise(() => {})),
    );
    expect(screen.queryByRole("button", { name: "Open the command line" })).not.toBeInTheDocument();
  });

  it("opens a shell, sends what is typed, and says why it ended", async () => {
    const calls = { input: [] as SendTerminalInputRequest[] };
    let finish = () => {};
    const end = new Promise<void>((resolve) => {
      finish = resolve;
    });
    renderWithApi(<TerminalCard projectId="a1" canManage />, api(calls, end));
    fireEvent.click(await screen.findByRole("button", { name: "Open the command line" }));
    expect(await screen.findByText(/Connected/)).toBeInTheDocument();
    const term = xterm.instances.at(-1);
    if (!term) throw new Error("no terminal");
    await waitFor(() => expect(term.written.join("")).toBe("alice@host:~$ "));
    // Only the fit add-on: no add-on that opens links or writes the
    // clipboard from what the shell prints.
    expect(term.addons.map((a) => (a as object).constructor.name)).toEqual(["FitAddon"]);
    await expectAccessible();

    term.typed?.("ls -la\r");
    await waitFor(() => expect(calls.input).toHaveLength(1));
    expect(calls.input[0]?.sessionId).toBe("s1");
    expect(new TextDecoder().decode(calls.input[0]?.data)).toBe("ls -la\r");

    finish();
    expect(await screen.findByText("The terminal closed: the shell exited.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(term.disposed).toBe(true);
    expect(screen.getByRole("button", { name: "Open the command line" })).toBeInTheDocument();
  });

  it("shows a refusal", async () => {
    renderWithApi(
      <TerminalCard projectId="a1" canManage />,
      api({ input: [] }, new Promise(() => {}), true),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Open the command line" }));
    expect(
      await screen.findByText("You have 4 terminals open; close one first."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open again" })).toBeInTheDocument();
  });
});
