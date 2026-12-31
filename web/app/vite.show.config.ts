// SPDX-License-Identifier: AGPL-3.0-only

import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { pictures } from "./show/pictures.ts";

/**
 * The show house: the console and the panel with answers that are made up (show/), for looking at
 * them without a server. It is a build of its own, and never a part of an installation.
 */
export default defineConfig({
  root: fileURLToPath(new URL("./show", import.meta.url)),
  publicDir: "../public",
  plugins: [react(), tailwindcss(), pictures()],
  build: { target: "es2023", outDir: "../dist-show", emptyOutDir: true },
});
