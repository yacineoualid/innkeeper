// SPDX-License-Identifier: Apache-2.0

import type { Preview } from "@storybook/react-vite";
import "./preview.css";

const preview: Preview = {
  globalTypes: {
    theme: {
      description: "Colour theme",
      toolbar: {
        title: "Theme",
        icon: "mirror",
        items: [
          { value: "light", title: "Light" },
          { value: "dark", title: "Dark" },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: { theme: "light" },
  decorators: [
    (Story, context) => {
      // The tokens switch on <html data-theme>, as in the app.
      document.documentElement.dataset.theme = context.globals.theme === "dark" ? "dark" : "light";
      return (
        <div className="p-6">
          <Story />
        </div>
      );
    },
  ],
  parameters: {
    layout: "fullscreen",
    // Accessibility violations fail the story in Storybook's test runs.
    a11y: { test: "error" },
  },
};

export default preview;
