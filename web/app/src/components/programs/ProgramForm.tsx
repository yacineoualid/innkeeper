// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Area,
  Level,
  type ListProgramsResponse,
  type May,
  type ProgramOfOthers,
} from "@innkeeper/api";
import {
  Button,
  Field,
  Notice,
  PrimaryButton,
  SegmentedControl,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { levelNames, readNetworks, soldElsewhere } from "../../lib/programs.ts";

/** How long a key is good, as somebody chooses it. "0" is without an end. */
export const lives = [
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
  { value: "365", label: "A year" },
  { value: "0", label: "Until somebody ends it" },
];

export const lifeOf = (value: string) =>
  value === "0" ? { noEnd: true } : { days: Number(value), noEnd: false };

export interface Wanted {
  name: string;
  projectId: string;
  may: { area: string; level: Level }[];
  onlyFrom: string[];
  life: string;
}

/** Makes a program, or changes what one may do. */
export function ProgramForm({
  data,
  program,
  busy,
  error,
  onSave,
  onCancel,
}: {
  data: ListProgramsResponse;
  /** The one to change; none for a new one. */
  program?: ProgramOfOthers;
  busy: boolean;
  error: string | undefined;
  onSave: (wanted: Wanted) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(program?.name ?? "");
  const [projectId, setProjectId] = useState(program?.projectId ?? "");
  const [levels, setLevels] = useState<Record<string, Level>>(() => read(program?.may ?? []));
  const [from, setFrom] = useState(program?.onlyFrom.join("\n") ?? "");
  const [life, setLife] = useState("365");
  // For a single project there is less: no bills, and no customers.
  const areas = data.areas
    .map((a) => ({ ...a, most: projectId ? a.mostInProject : a.most }))
    .filter((a) => a.most !== Level.UNSPECIFIED);
  const may = areas.flatMap((a) => {
    const level = Math.min(levels[a.id] ?? Level.UNSPECIFIED, a.most) as Level;
    return level === Level.UNSPECIFIED ? [] : [{ area: a.id, level }];
  });
  function save(event: FormEvent) {
    event.preventDefault();
    onSave({ name, projectId, may, onlyFrom: readNetworks(from), life });
  }
  return (
    <form
      aria-label={program ? `Change ${program.name}` : "Make a program"}
      onSubmit={save}
      className="flex flex-col gap-4 rounded-md border border-line p-4"
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field
          label="Name"
          hint="The audit log says that it was this one."
          required
          maxLength={60}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        {!program && data.projects.length > 0 && (
          <SelectField label="For" value={projectId} onChange={(e) => setProjectId(e.target.value)}>
            <option value="">All that is here</option>
            {data.projects.map((p) => (
              <option key={p.id} value={p.id}>
                Only the project {p.name}
              </option>
            ))}
          </SelectField>
        )}
      </div>
      <fieldset className="flex flex-col gap-1">
        <legend className="mb-1 text-sm font-medium">What it may do</legend>
        {!program && areas.some((a) => a.id === soldElsewhere) && (
          <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-2">
            <Button
              size="sm"
              onClick={() => {
                setName(name || "WHMCS");
                setLevels(forWHMCS);
              }}
            >
              Tick what WHMCS needs
            </Button>
            <p className="text-xs text-fg-muted">
              Then you sell there what runs here, and it gets nothing else. Enter the address of its
              server below, so that the key works from nowhere else.
            </p>
          </div>
        )}
        <p className="text-xs text-fg-muted">
          Whoever finds a key can do all of this, at any hour. So tick no more than the program
          needs.
        </p>
        <ul className="divide-y divide-line">
          {areas.map((a) => (
            <AreaRow
              key={a.id}
              area={a}
              level={Math.min(levels[a.id] ?? Level.UNSPECIFIED, a.most) as Level}
              onChange={(level) => setLevels({ ...levels, [a.id]: level })}
            />
          ))}
        </ul>
      </fieldset>
      <div className="grid gap-4 sm:grid-cols-2">
        <TextArea
          label="Only from these addresses"
          hint="Such as 203.0.113.7 or 2001:db8::/48, one in a line. Empty for everywhere."
          rows={2}
          value={from}
          onChange={(e) => setFrom(e.target.value)}
        />
        {!program && (
          <SelectField
            label="Its key is good for"
            hint="The owners get an email two weeks before, and three days before."
            value={life}
            onChange={(e) => setLife(e.target.value)}
          >
            {lives.map((l) => (
              <option key={l.value} value={l.value}>
                {l.label}
              </option>
            ))}
          </SelectField>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <PrimaryButton type="submit" busy={busy}>
          {program ? "Save" : "Make it, with a key"}
        </PrimaryButton>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/** What the module for WHMCS needs (ADR-0065), and no more. */
const forWHMCS: Record<string, Level> = { [soldElsewhere]: Level.ALL, letting_in: Level.CHANGE };

const read = (may: May[]) => Object.fromEntries(may.map((m) => [m.area, m.level]));

function AreaRow({
  area,
  level,
  onChange,
}: {
  area: Pick<Area, "id" | "name" | "about" | "all" | "most">;
  level: Level;
  onChange: (level: Level) => void;
}) {
  const options = [Level.UNSPECIFIED, Level.SEE, Level.CHANGE, Level.ALL].filter(
    (l) => l <= area.most,
  );
  return (
    <li className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 py-3">
      <div className="min-w-0 flex-1 basis-64">
        <p className="text-sm font-medium">{area.name}</p>
        <p className="text-xs text-fg-muted">
          {area.about}.
          {level === Level.ALL && (
            <span className="text-warning-fg">
              {" "}
              With all, it can {area.all}, without a passkey.
            </span>
          )}
        </p>
      </div>
      <SegmentedControl
        legend={area.name}
        hideLegend
        name={area.id}
        options={options.map((l) => ({ value: String(l), label: levelNames[l] }))}
        value={String(level)}
        onChange={(v) => onChange(Number(v) as Level)}
      />
    </li>
  );
}
