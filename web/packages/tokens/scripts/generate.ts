// SPDX-License-Identifier: Apache-2.0

// Writes tokens.css and theme.css from the TypeScript sources.
// Run with `pnpm tokens` from web/.

import { writeFileSync } from "node:fs";
import { themeCSS, tokensCSS } from "../src/css.ts";

const root = new URL("../", import.meta.url);
writeFileSync(new URL("tokens.css", root), tokensCSS());
writeFileSync(new URL("theme.css", root), themeCSS());
console.log("wrote tokens.css and theme.css");
