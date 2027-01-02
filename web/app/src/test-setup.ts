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

/**
 * It is always the same morning in the tests, and the time goes on from there. So none breaks because a year ends, or
 * because something in its made-up data has become too old. A test that needs another day says so itself.
 */
const RealDate = Date;
const later = RealDate.UTC(2026, 11, 30, 8, 11) - RealDate.now();
const now = () => RealDate.now() + later;
globalThis.Date = new Proxy(RealDate, {
  construct: (real, given) => Reflect.construct(real, given.length === 0 ? [now()] : given),
  get: (real, name) => (name === "now" ? now : Reflect.get(real, name)),
});
