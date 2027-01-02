// SPDX-License-Identifier: AGPL-3.0-only

import type { Made } from "../transport.ts";
import { beginning } from "./beginning.ts";
import { answersBehind } from "./behind.ts";
import { rest } from "./console.ts";
import { figures } from "./figures.ts";
import { finding } from "./find.ts";
import { front } from "./front.ts";
import { getsIn } from "./getsin.ts";
import { hosting } from "./hosting.ts";
import { happenings } from "./lately.ts";
import { machines } from "./machines.ts";
import { money } from "./money.ts";
import { moving } from "./moves.ts";
import { names } from "./names.ts";
import { needs } from "./needs.ts";
import { others } from "./others.ts";
import { owed } from "./owed.ts";
import { people } from "./people.ts";
import { whatRuns } from "./runs.ts";
import { safe } from "./safe.ts";
import { settled } from "./set.ts";
import { support } from "./support.ts";
import { watched } from "./watched.ts";

/** All that is made up, by subject. */
export const answers = (): Made[] => [
  ...people(),
  ...getsIn(),
  ...hosting(),
  ...whatRuns(),
  ...safe(),
  ...happenings(),
  ...machines(),
  ...money(),
  ...owed(),
  ...names(),
  ...figures(),
  ...support(),
  ...needs(),
  ...finding(),
  ...answersBehind(),
  ...rest(),
  ...watched(),
  ...settled(),
  ...others(),
  ...moving(),
  ...front(),
  // Last, as her answers are others than those of Jonas.
  ...beginning(),
];
