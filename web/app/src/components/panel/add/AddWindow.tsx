// SPDX-License-Identifier: AGPL-3.0-only

import { lazy, Suspense } from "react";
import type { Adding } from "../../../lib/windows.ts";

// Nobody fetches a window before somebody opens it.
const AddMailbox = lazy(() => import("./AddMailbox.tsx").then((m) => ({ default: m.AddMailbox })));
const AddDomain = lazy(() => import("./AddDomain.tsx").then((m) => ({ default: m.AddDomain })));
const AddDatabase = lazy(() =>
  import("./AddDatabase.tsx").then((m) => ({ default: m.AddDatabase })),
);

/** The small window in which somebody adds a mailbox, a domain or a database, over the page on which they are (ADR-0081). */
export function AddWindow({ add, onClose }: { add?: Adding; onClose: () => void }) {
  if (!add) return null;
  const { what, ...rest } = add;
  return (
    <Suspense>
      {what === "mailbox" ? (
        <AddMailbox {...rest} onClose={onClose} />
      ) : what === "domain" ? (
        <AddDomain {...rest} onClose={onClose} />
      ) : (
        <AddDatabase {...rest} onClose={onClose} />
      )}
    </Suspense>
  );
}
