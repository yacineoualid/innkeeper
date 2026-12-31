// SPDX-License-Identifier: AGPL-3.0-only

import type { Made } from "../transport.ts";
import { rest } from "./console.ts";
import { hosting } from "./hosting.ts";
import { money } from "./money.ts";
import { needs } from "./needs.ts";
import { people } from "./people.ts";
import { support } from "./support.ts";

/** All that is made up, by subject. */
export const answers = (): Made[] => [
  ...people(),
  ...hosting(),
  ...money(),
  ...support(),
  ...needs(),
  ...rest(),
];
