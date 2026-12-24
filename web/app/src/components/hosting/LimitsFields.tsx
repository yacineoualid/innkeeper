// SPDX-License-Identifier: AGPL-3.0-only

import { Field } from "@innkeeper/ui";
import { type LimitsDraft, limitRanges } from "../../lib/hosting.ts";

/** The limits of an account, as number inputs. */
export function LimitsFields({
  legend,
  draft,
  diskLimited,
  onChange,
}: {
  legend: string;
  /** Whether the server holds accounts to their limit on disk space. */
  diskLimited: boolean;
  draft: LimitsDraft;
  onChange: (draft: LimitsDraft) => void;
}) {
  const r = limitRanges;
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">{legend}</legend>
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Field
          label="CPU (percent)"
          hint={`100 is one core; ${r.cpuPercent.min} to ${r.cpuPercent.max}.`}
          type="number"
          inputMode="numeric"
          min={r.cpuPercent.min}
          max={r.cpuPercent.max}
          value={draft.cpuPercent}
          onChange={(e) => onChange({ ...draft, cpuPercent: e.target.value })}
        />
        <Field
          label="Memory (MiB)"
          hint={`1024 MiB is 1 GiB; ${r.memoryMiB.min} to ${r.memoryMiB.max}.`}
          type="number"
          inputMode="numeric"
          min={r.memoryMiB.min}
          max={r.memoryMiB.max}
          value={draft.memoryMiB}
          onChange={(e) => onChange({ ...draft, memoryMiB: e.target.value })}
        />
        <Field
          label="Processes"
          hint={`Processes and threads; ${r.processes.min} to ${r.processes.max}.`}
          type="number"
          inputMode="numeric"
          min={r.processes.min}
          max={r.processes.max}
          value={draft.processes}
          onChange={(e) => onChange({ ...draft, processes: e.target.value })}
        />
        <Field
          label="Disk space (GiB)"
          hint="With its containers, without its databases. Empty for no limit."
          type="number"
          inputMode="decimal"
          step="any"
          min={r.diskGiB.min}
          max={r.diskGiB.max}
          value={draft.diskGiB}
          onChange={(e) => onChange({ ...draft, diskGiB: e.target.value })}
        />
      </div>
      {!diskLimited && draft.diskGiB.trim() !== "" && (
        <p className="text-xs text-fg-muted">
          Disk limits are off on the server. This one is kept, and holds once they are turned on, on
          the server’s page.
        </p>
      )}
    </fieldset>
  );
}
