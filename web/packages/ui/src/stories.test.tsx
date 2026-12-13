// SPDX-License-Identifier: Apache-2.0

// Every story is also a test: it must render, and axe must find no WCAG 2.2
// A or AA violation in it. Colour contrast cannot be measured in jsdom; the
// tokens' own tests check it, and Storybook's accessibility panel checks it
// in a browser.

import { composeStories } from "@storybook/react-vite";
import { render } from "@testing-library/react";
import axe from "axe-core";
import type { ComponentType } from "react";
import { describe, expect, it } from "vitest";

// biome-ignore lint/suspicious/noExplicitAny: story modules have any exports
const modules = import.meta.glob<any>("./*.stories.tsx", { eager: true });

describe.each(Object.entries(modules))("%s", (_path, module) => {
  const stories = Object.entries(composeStories(module)) as [string, ComponentType][];

  it.each(stories)("%s has no accessibility violations", async (_name, Story) => {
    render(<Story />);
    const results = await axe.run(document.body, {
      runOnly: {
        type: "tag",
        values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22a", "wcag22aa"],
      },
      rules: { "color-contrast": { enabled: false } },
    });
    expect(
      results.violations.map(
        (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
      ),
    ).toEqual([]);
  });
});
