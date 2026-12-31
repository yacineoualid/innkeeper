// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { MyMessage } from "@innkeeper/api";
import { cx } from "@innkeeper/ui";
import { atWhen } from "../../../lib/glance.ts";
import { FilesOf } from "../Files.tsx";
import { Linked } from "../Messages.tsx";

/** What was written, as people know it from their phone: one's own at one side, the host's at the other. */
export function Talk({
  messages,
  me,
  host,
}: {
  messages: MyMessage[];
  /** The name of whoever reads it. */
  me: string;
  host: string;
}) {
  return (
    <ol aria-label="What was written" className="flex flex-col gap-5 text-sm">
      {messages.map((m) => (
        <Said key={m.id} message={m} me={me} host={host} />
      ))}
    </ol>
  );
}

function Said({ message: m, me, host }: { message: MyMessage; me: string; host: string }) {
  const own = !m.fromHost;
  const name = own
    ? m.name === me
      ? "You"
      : m.name || "Somebody who left"
    : [m.name, host || "your host"].filter(Boolean).join(", ");
  return (
    <li className={cx("flex items-end gap-3", own && "flex-row-reverse")}>
      <span
        aria-hidden
        className={cx(
          "grid size-9 shrink-0 place-items-center font-semibold",
          own ? "rounded-full bg-track" : "rounded-t-full rounded-b-md bg-primary text-on-primary",
        )}
      >
        {(m.name || host || "?").charAt(0).toUpperCase()}
      </span>
      <div className={cx("flex max-w-[85%] min-w-0 flex-col gap-1.5", own && "items-end")}>
        <p className="[overflow-wrap:anywhere] text-fg-muted">
          <span className="font-semibold text-fg">{name}</span>
          {m.at && `, ${atWhen(timestampDate(m.at))}`}
        </p>
        <div
          className={cx(
            "flex max-w-full flex-col gap-3 rounded-2xl border px-4 py-3",
            own
              ? "rounded-br-md border-transparent bg-primary-soft"
              : "rounded-bl-md border-line bg-surface",
          )}
        >
          {m.text ? (
            <p className="[overflow-wrap:anywhere] whitespace-pre-line">
              {m.fromHost ? <Linked text={m.text} /> : m.text}
            </p>
          ) : (
            <p className="text-fg-muted">Without words.</p>
          )}
          <FilesOf files={m.files} leftOut={m.leftOut} />
          {m.hadSecret && (
            <p className="text-fg-muted">
              {m.secretThere
                ? "You sent something secret with it. It is erased when the question is closed."
                : "You sent something secret with it. It is erased."}
            </p>
          )}
        </div>
      </div>
    </li>
  );
}
