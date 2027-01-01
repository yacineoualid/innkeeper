// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampFromDate } from "@bufbuild/protobuf/wkt";
import type { Move } from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Dialog, DialogClose, Field, Notice } from "@innkeeper/ui";
import { type ReactNode, useState } from "react";
import { wasLive } from "../../lib/switches.ts";

/** What the input for a time takes: such as 2027-01-31T02:00, in the reader's own time zone. */
export const forInput = (d: Date) =>
  new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);

/** The next night, when hosts do such things. */
function nextNight(now = new Date()) {
  const d = new Date(now);
  d.setHours(2, 0, 0, 0);
  if (d <= now) d.setDate(d.getDate() + 1);
  return d;
}

/** Asks when accounts are to be switched over, and says what happens then (ADR-0064). */
export function SwitchDialog({
  moves,
  host,
  disabled,
  busy,
  error,
  tonight = false,
  trigger,
  quiet = false,
  onSwitch,
}: {
  moves: Move[];
  host: string;
  /** Something is in the way, as the page says. */
  disabled?: boolean;
  busy: boolean;
  error?: string | undefined;
  /** Most do it at night, when they are asked about many at once. */
  tonight?: boolean;
  /** The button for it, if it is another than "Switch … over". */
  trigger?: ReactNode;
  /** Something else comes first on the page. */
  quiet?: boolean;
  onSwitch: (what: { notBefore?: Timestamp; overwrite: boolean }) => Promise<boolean>;
}) {
  const [asking, setAsking] = useState(false);
  const [when, setWhen] = useState(tonight ? "later" : "now");
  const [at, setAt] = useState(() => forInput(nextNight()));
  const [overwrite, setOverwrite] = useState(false);
  const n = moves.length;
  const what = n === 1 ? (moves[0]?.accountName ?? "") : `${n} accounts`;
  const before = moves.filter(wasLive);
  const time = new Date(at);
  const wrong =
    when === "later" && !(time.getTime() > Date.now())
      ? "Choose a time that is still to come."
      : undefined;
  return (
    <Dialog
      title={`Switch ${what} over?`}
      description={
        n === 1
          ? "Its visitors read One moment while the last copy is made, usually for a minute or two. Then it is here."
          : "A few go at once, as many as accounts are fetched at once. Visitors of each read One moment while its last copy is made, usually for a minute or two."
      }
      open={asking}
      onOpenChange={setAsking}
      trigger={
        trigger ?? (
          <Button variant={quiet ? "secondary" : "primary"} disabled={disabled || n === 0}>
            Switch {n === 0 ? "accounts" : what} over
          </Button>
        )
      }
      footer={
        <>
          <DialogClose asChild>
            <Button>Not yet</Button>
          </DialogClose>
          <Button
            variant="primary"
            busy={busy}
            disabled={wrong !== undefined || (before.length > 0 && !overwrite)}
            onClick={async () => {
              const ok = await onSwitch({
                ...(when === "later" ? { notBefore: timestampFromDate(time) } : {}),
                overwrite,
              });
              if (ok) setAsking(false);
            }}
          >
            {when === "later" ? "Switch over then" : "Switch over now"}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <ChoiceGroup
          legend="When"
          name="when"
          value={when}
          onChange={setWhen}
          choices={[
            { value: "now", label: "Now" },
            {
              value: "later",
              label: "At a time",
              hint: "You get an email about what became of it.",
            },
          ]}
        />
        {when === "later" && (
          <Field
            label="Time"
            hint={`In your time zone, ${Intl.DateTimeFormat().resolvedOptions().timeZone}.`}
            type="datetime-local"
            value={at}
            onChange={(e) => setAt(e.target.value)}
            {...(wrong ? { error: wrong } : {})}
          />
        )}
        <div>
          <p className="font-medium">This changes on {host}</p>
          <ul className="mt-1 list-disc ps-5 text-fg-muted">
            <li>Its sites show One moment, and then lead visitors here.</li>
            <li>Its scheduled jobs stop, and run here.</li>
            <li>Mail that comes there is passed on to here.</li>
            <li>The DNS records that lead there lead here.</li>
          </ul>
          <p className="mt-2 text-fg-muted">
            Nothing is deleted there. If something does not work before the project is open here,
            the old sites go on by themselves. Afterwards, one click goes back.
          </p>
        </div>
        {before.length > 0 && (
          <Checkbox
            label={
              n === 1
                ? "Overwrite what was written here"
                : `Overwrite what was written into ${before.length === 1 ? "one of them" : `${before.length} of them`} here`
            }
            hint="Before somebody went back, visitors came here. What they wrote is still in the project, and the last copy replaces it."
            checked={overwrite}
            onChange={(e) => setOverwrite(e.target.checked)}
          />
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Dialog>
  );
}
