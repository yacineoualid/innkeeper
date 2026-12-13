// SPDX-License-Identifier: AGPL-3.0-only

import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// jsdom does not implement scrolling; the router calls it on navigation.
window.scrollTo = () => {};

// jsdom lacks these; Radix's menus and dialogs use them.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
for (const name of ["hasPointerCapture", "releasePointerCapture", "scrollIntoView"] as const) {
  // biome-ignore lint/suspicious/noExplicitAny: filling in a missing DOM method
  (Element.prototype as any)[name] ??= () => false;
}

afterEach(cleanup);
