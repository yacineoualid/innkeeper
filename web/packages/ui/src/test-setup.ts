// SPDX-License-Identifier: Apache-2.0

import "@testing-library/jest-dom/vitest";
import { setProjectAnnotations } from "@storybook/react-vite";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";
import preview from "../.storybook/preview.tsx";

// Stories rendered in tests get the same decorators as in Storybook.
setProjectAnnotations(preview);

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
