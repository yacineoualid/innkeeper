// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import type { ConnectRouter, Transport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { AuthService, GetCurrentUserResponseSchema } from "@innkeeper/api";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { fireEvent, render, screen } from "@testing-library/react";
import axe from "axe-core";
import type { ReactNode } from "react";
import { expect, vi } from "vitest";

/**
 * Renders ui inside a router and the API providers, with transport. An
 * answer stays fresh for as long as in the app (main.tsx). The page is at an
 * address, for links that say whether they are the open one.
 */
export function renderWithApi(ui: ReactNode, transport: Transport, at = "/") {
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: 30_000, retry: false } },
  });
  const router = createRouter({
    routeTree: createRootRoute({ component: () => ui }),
    history: createMemoryHistory({ initialEntries: [at] }),
  });
  return render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </TransportProvider>,
  );
}

/** What whoever answers tickets may do, and a little more: they also read bills. */
export const deskWorker = [
  "customers.read",
  "projects.read",
  "billing.read",
  "support.read",
  "support.answer",
  "answers.manage",
];

/** Answers who is signed in: a member of the staff, unless me says otherwise. */
export function signedIn(
  service: ConnectRouter["service"],
  me: MessageInitShape<typeof GetCurrentUserResponseSchema> = { role: "owner" },
) {
  service(AuthService, { getCurrentUser: () => create(GetCurrentUserResponseSchema, me) });
}

/** Fakes a browser with passkey support; returns the credentials mocks. */
export function fakePasskeys(supported = true) {
  const credentials = { create: vi.fn(), get: vi.fn() };
  Object.defineProperty(navigator, "credentials", { value: credentials, configurable: true });
  Object.defineProperty(window, "isSecureContext", { value: supported, configurable: true });
  if (supported) vi.stubGlobal("PublicKeyCredential", class {});
  return credentials;
}

const buffer = (...values: number[]) => new Uint8Array(values).buffer;

/** A fake answer to navigator.credentials.get(). */
export function fakeAssertion() {
  return {
    id: "AQI",
    rawId: buffer(1, 2),
    type: "public-key",
    authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: {
      clientDataJSON: buffer(3),
      authenticatorData: buffer(4),
      signature: buffer(5),
      userHandle: buffer(6),
    },
  };
}

/** A fake answer to navigator.credentials.create(). */
export function fakeRegistration() {
  return {
    id: "AQI",
    rawId: buffer(1, 2),
    type: "public-key",
    authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: {
      clientDataJSON: buffer(3),
      attestationObject: buffer(4),
      getTransports: () => ["internal"],
    },
  };
}

/**
 * Fails if axe finds a WCAG 2.2 A or AA violation in the page. Colour
 * contrast cannot be measured in jsdom; the tokens' tests check it.
 */
export async function expectAccessible(root: Element = document.body) {
  const results = await axe.run(root, {
    runOnly: {
      type: "tag",
      values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22a", "wcag22aa"],
    },
    rules: { "color-contrast": { enabled: false } },
  });
  expect(
    results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`),
  ).toEqual([]);
}

/**
 * Loads the small windows in which one adds something. Each comes with the first one who opens it, and in a test that
 * would count as the time a page takes.
 */
export async function loadWindows() {
  await Promise.all([
    import("./panel/add/AddMailbox.tsx"),
    import("./panel/add/AddDomain.tsx"),
    import("./panel/add/AddDatabase.tsx"),
  ]);
}

/** Opens the menu of a button, and chooses something in it. */
export async function choose(menu: string, item: string) {
  fireEvent.keyDown(await screen.findByRole("button", { name: menu }), { key: "Enter" });
  fireEvent.click(await screen.findByRole("menuitem", { name: item }));
}
