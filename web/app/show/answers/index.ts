// SPDX-License-Identifier: AGPL-3.0-only

import type { Made } from "../transport.ts";
import { rest } from "./console.ts";
import { finding } from "./find.ts";
import { hosting } from "./hosting.ts";
import { happenings } from "./lately.ts";
import { money } from "./money.ts";
import { needs } from "./needs.ts";
import { people } from "./people.ts";
import { support } from "./support.ts";

/** All that is made up, by subject. */
export const answers = (): Made[] => [
  ...people(),
  ...hosting(),
  ...happenings(),
  ...money(),
  ...support(),
  ...needs(),
  ...finding(),
  ...rest(),
];
