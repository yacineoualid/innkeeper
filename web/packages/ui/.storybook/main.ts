// SPDX-License-Identifier: Apache-2.0

import type { StorybookConfig } from "@storybook/react-vite";
import tailwindcss from "@tailwindcss/vite";

const config: StorybookConfig = {
  stories: ["../src/**/*.stories.tsx"],
  addons: ["@storybook/addon-a11y"],
  framework: { name: "@storybook/react-vite", options: {} },
  core: { disableTelemetry: true },
  // Argument tables come from each story's args, not from parsing types,
  // which would need react-docgen.
  typescript: { reactDocgen: false },
  viteFinal(config) {
    config.plugins = [...(config.plugins ?? []), tailwindcss()];
    // Radix marks its modules "use client", which means nothing outside a
    // server-components framework; the bundler warns about every one.
    const options = config.build?.rolldownOptions ?? config.build?.rollupOptions ?? {};
    const previous = options.onwarn;
    config.build = {
      ...config.build,
      // The preview carries Storybook and axe-core: large, and only for us.
      chunkSizeWarningLimit: 1500,
      rolldownOptions: {
        ...options,
        onwarn(warning, warn) {
          if (warning.code === "MODULE_LEVEL_DIRECTIVE") return;
          if (previous) previous(warning, warn);
          else warn(warning);
        },
      },
    };
    return config;
  },
};

export default config;
