// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  ElsewhereService,
  type FreeProject,
  type ListSoldResponse,
  type ProgramOfOthers,
} from "@innkeeper/api";
import { Button, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";

/** How many projects are listed at once. The rest is found by its name. */
const shown = 50;

/**
 * What a program such as WHMCS sells of what runs here (ADR-0065): it reaches these projects and no
 * others. Those that were here before can be given to it.
 */
export function Sold({ program }: { program: ProgramOfOthers }) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(ElsewhereService.method.listSold, {
    programId: program.id,
  });
  const { busy, error: failed, run } = useAction(refetch);
  const [giving, setGiving] = useState(false);
  const [look, setLook] = useState("");
  const [taking, setTaking] = useState("");
  const [said, setSaid] = useState("");
  const service = createClient(ElsewhereService, transport);
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  const found = data.sold.filter((s) => matches(look, s.projectName, s.customerName, s.number));
  return (
    <section
      aria-label={`What ${program.name} sells`}
      className="flex flex-col gap-3 rounded-md border border-line p-3"
    >
      <p className="text-sm text-fg-muted">
        {program.name} reaches these projects, and no others. If you remove one here, it goes on
        billing for it: end it there instead.
      </p>
      <p role="status" className={said ? "text-sm" : "sr-only"}>
        {said}
      </p>
      {data.sold.length === 0 && <p className="text-sm">It has none yet.</p>}
      {data.sold.length > 10 && (
        <Field
          label="Find"
          type="search"
          value={look}
          onChange={(e) => setLook(e.target.value)}
          placeholder="Project, customer or number"
        />
      )}
      {found.length > 0 && (
        <ul aria-label={`Projects of ${program.name}`} className="divide-y divide-line">
          {found.slice(0, shown).map((s) => (
            <li key={s.projectId} className="flex flex-col gap-2 py-2">
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                <div className="min-w-0 flex-1 basis-56">
                  <Link
                    to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                    params={{ projectId: s.projectId, section: undefined }}
                    className="font-medium underline underline-offset-4"
                  >
                    {s.projectName}
                  </Link>
                  <p className="text-xs text-fg-muted">
                    {s.number
                      ? `Number ${s.number} there`
                      : "It has not asked for it yet, and finds it by its name and a domain"}
                    {s.customerName && ` · ${s.customerName}`}
                    {s.givenAt && ` · Given to it on ${formatTime(s.givenAt)}`}
                  </p>
                </div>
                {taking !== s.projectId && (
                  <Button
                    size="sm"
                    aria-label={`Take it back…: ${s.projectName}`}
                    onClick={() => setTaking(s.projectId)}
                  >
                    Take it back…
                  </Button>
                )}
              </div>
              {taking === s.projectId && (
                <Notice tone="warning">
                  <div className="flex flex-col gap-3">
                    <p>
                      {program.name} cannot change, suspend or end {s.projectName} any more, and
                      goes on billing for it. The project stays as it is, and also suspended if it
                      is: then you let it go on.
                    </p>
                    <div className="flex flex-wrap gap-2">
                      <Button
                        variant="primary"
                        busy={busy === s.projectId}
                        onClick={() =>
                          void run(s.projectId, () =>
                            service.takeProject({ programId: program.id, projectId: s.projectId }),
                          ).then((ok) => {
                            if (!ok) return;
                            setTaking("");
                            setSaid(`${s.projectName} is yours to look after again.`);
                          })
                        }
                      >
                        Take {s.projectName} back
                      </Button>
                      <Button onClick={() => setTaking("")}>Leave it</Button>
                    </div>
                  </div>
                </Notice>
              )}
            </li>
          ))}
        </ul>
      )}
      {found.length > shown && (
        <p className="text-xs text-fg-muted">
          {shown} of {found.length} are listed. Find the others by name.
        </p>
      )}
      {look && found.length === 0 && <p className="text-sm">None of them is called so.</p>}
      {failed && !giving && <Notice tone="danger">{failed}</Notice>}
      {giving ? (
        <Give
          program={program}
          free={data.free}
          busy={busy === "give"}
          error={failed}
          onCancel={() => setGiving(false)}
          onGive={(ids) =>
            void run("give", async () => {
              const res = await service.giveProjects({ programId: program.id, projectIds: ids });
              setSaid(
                res.given === 1
                  ? `${program.name} looks after one more project.`
                  : `${program.name} looks after ${res.given} more projects.`,
              );
            }).then((ok) => ok && setGiving(false))
          }
        />
      ) : (
        <div>
          <Button
            size="sm"
            disabled={data.free.length === 0}
            aria-label={`Give it projects…: ${program.name}`}
            onClick={() => {
              setSaid("");
              setGiving(true);
            }}
          >
            Give it projects…
          </Button>
        </div>
      )}
    </section>
  );
}

const matches = (look: string, ...in_: string[]) =>
  in_.some((t) => t.toLowerCase().includes(look.trim().toLowerCase()));

const oldServers = (free: ListSoldResponse["free"]) =>
  [...new Set(free.map((f) => f.from).filter(Boolean))].sort();

function Give({
  program,
  free,
  busy,
  error,
  onGive,
  onCancel,
}: {
  program: ProgramOfOthers;
  free: FreeProject[];
  busy: boolean;
  error: string | undefined;
  onGive: (ids: string[]) => void;
  onCancel: () => void;
}) {
  const servers = oldServers(free);
  const [from, setFrom] = useState("");
  const [look, setLook] = useState("");
  const [chosen, setChosen] = useState<string[]>([]);
  const listed = free.filter(
    (f) => (from === "" || f.from === from) && matches(look, f.name, f.domain, f.customerName),
  );
  const all = listed.length > 0 && listed.every((f) => chosen.includes(f.id));
  const ids = new Set(listed.map((f) => f.id));
  return (
    <form
      aria-label={`Give projects to ${program.name}`}
      onSubmit={(e) => {
        e.preventDefault();
        onGive(chosen);
      }}
      className="flex flex-col gap-3 border-t border-line pt-3"
    >
      <p className="text-sm">
        Choose those that {program.name} sells already, such as accounts that came here from cPanel.
        It finds each by its user name and one of its domains, and nothing is made twice. From then
        on, whoever has its key can suspend and end them, and let in their customers.
      </p>
      <div className="grid gap-3 sm:grid-cols-2">
        {servers.length > 0 && (
          <SelectField label="Came from" value={from} onChange={(e) => setFrom(e.target.value)}>
            <option value="">Anywhere</option>
            {servers.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </SelectField>
        )}
        <Field
          label="Find"
          type="search"
          value={look}
          onChange={(e) => setLook(e.target.value)}
          placeholder="Project, domain or customer"
        />
      </div>
      {listed.length > 0 ? (
        <fieldset className="flex flex-col gap-2">
          <legend className="sr-only">Projects</legend>
          <Checkbox
            label={`All ${listed.length} that are listed`}
            checked={all}
            onChange={() =>
              setChosen(
                all
                  ? chosen.filter((id) => !ids.has(id))
                  : [...new Set([...chosen, ...listed.map((f) => f.id)])],
              )
            }
          />
          <div className="flex max-h-72 flex-col gap-2 overflow-y-auto border-t border-line pt-2">
            {listed.slice(0, 500).map((f) => (
              <Checkbox
                key={f.id}
                label={f.name}
                hint={
                  [f.domain || "No domain yet, so it cannot be found", f.customerName]
                    .filter(Boolean)
                    .join(" · ") || undefined
                }
                checked={chosen.includes(f.id)}
                onChange={(e) =>
                  setChosen(
                    e.target.checked ? [...chosen, f.id] : chosen.filter((id) => id !== f.id),
                  )
                }
              />
            ))}
          </div>
        </fieldset>
      ) : (
        <p className="text-sm">None fits.</p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy} disabled={chosen.length === 0}>
          {chosen.length === 1 ? "Give it this one" : `Give it these ${chosen.length || ""}`.trim()}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
