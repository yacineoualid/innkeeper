// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListProgramsResponse,
  type ProgramKey,
  type ProgramOfOthers,
  ProgramService,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, SelectField, Switch } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { soldElsewhere, troubles, whatItMay } from "../../lib/programs.ts";
import { useAction } from "../domains/useAction.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { lifeOf, lives, ProgramForm } from "./ProgramForm.tsx";
import { Sold } from "./Sold.tsx";

/** A key that was made just now. Nobody can read it again. */
interface Made {
  program: string;
  key: string;
}

/**
 * Programs of others and their keys (ADR-0057): a customer's, for what is their own, those of a reseller for what
 * they look after (ADR-0069), or without either the host's.
 */
export function Programs({
  customerId = "",
  resellerId = "",
  title,
  intro,
  own = false,
}: {
  customerId?: string;
  resellerId?: string;
  /** Whether a customer's owner looks, and not the staff. */
  own?: boolean;
  title: string;
  intro: string;
}) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(ProgramService.method.listPrograms, {
    customerId,
    resellerId,
  });
  const ofOthers = customerId !== "" || resellerId !== "";
  const { busy, error: failed, run } = useAction(refetch);
  const [making, setMaking] = useState(false);
  const [made, setMade] = useState<Made>();
  return (
    <Card title={title}>
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">
          {intro}{" "}
          <Link
            to={own ? "/panel/programs/interface" : "/console/programs/interface"}
            className="underline underline-offset-4"
          >
            What programs can call
          </Link>
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {made && <NewKey made={made} url={data?.url ?? ""} onDone={() => setMade(undefined)} />}
        {data && data.programs.length === 0 && !making && (
          <p className="text-fg-muted">There is none yet.</p>
        )}
        {data && data.programs.length > 0 && (
          <ul aria-label={title} className="divide-y divide-line rounded-md border border-line">
            {data.programs.map((p) => (
              <Item
                key={p.id}
                program={p}
                data={data}
                ofOthers={ofOthers}
                onChange={refetch}
                onMade={setMade}
              />
            ))}
          </ul>
        )}
        {data && ofOthers && !data.customersCan ? (
          <Notice tone="info">
            {data.programs.length > 0
              ? "Your host has turned off programs for its customers. Those that are here do nothing."
              : "Your host has turned off programs for its customers."}
          </Notice>
        ) : (
          data &&
          (making ? (
            <ProgramForm
              data={data}
              busy={busy !== ""}
              error={failed}
              onCancel={() => setMaking(false)}
              onSave={(w) =>
                void run("make", async () => {
                  const res = await createClient(ProgramService, transport).createProgram({
                    customerId,
                    resellerId,
                    name: w.name,
                    projectId: w.projectId,
                    may: w.may,
                    onlyFrom: w.onlyFrom,
                    keyLife: lifeOf(w.life),
                  });
                  setMade({ program: res.program?.name ?? w.name, key: res.key });
                }).then((ok) => ok && setMaking(false))
              }
            />
          ) : (
            <div>
              <Button
                disabled={data.programs.length >= data.most}
                onClick={() => {
                  setMade(undefined);
                  setMaking(true);
                }}
              >
                <KeyRound aria-hidden size={14} />
                Make a program…
              </Button>
            </div>
          ))
        )}
      </div>
    </Card>
  );
}

function NewKey({ made, url, onDone }: { made: Made; url: string; onDone: () => void }) {
  return (
    <Notice tone="success">
      <div className="flex flex-col gap-3">
        <p>
          This is the key of <strong>{made.program}</strong>. Copy it into the program now:{" "}
          <strong>nobody can read it again</strong>, not even we. Send it to nobody by email.
        </p>
        <CopyField label="Key" value={made.key} />
        <CopyField
          label="Command to try it"
          caption="To try it, such as with a list of the projects"
          value={`curl '${url}/projects' -H 'Authorization: Bearer ${made.key}'`}
        />
        <div>
          <Button onClick={onDone}>I have it</Button>
        </div>
      </div>
    </Notice>
  );
}

function Item({
  program: p,
  data,
  ofOthers,
  onChange,
  onMade,
}: {
  program: ProgramOfOthers;
  data: ListProgramsResponse;
  /** Not the host's. */
  ofOthers: boolean;
  onChange: () => Promise<unknown>;
  onMade: (made: Made) => void;
}) {
  const programs = createClient(ProgramService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [open, setOpen] = useState<"change" | "key" | "remove">();
  const [sells, setSells] = useState(false);
  const [life, setLife] = useState("365");
  const wrong = troubles(p, new Date());
  const another = p.keys.length === 0 ? "Make a key…" : "Make a second key…";
  if (open === "change")
    return (
      <li className="p-3">
        <ProgramForm
          data={data}
          program={p}
          busy={busy !== ""}
          error={error}
          onCancel={() => setOpen(undefined)}
          onSave={(w) =>
            void run("change", () =>
              programs.changeProgram({
                id: p.id,
                name: w.name,
                may: w.may,
                onlyFrom: w.onlyFrom,
              }),
            ).then((ok) => ok && setOpen(undefined))
          }
        />
      </li>
    );
  return (
    <li className="flex flex-col gap-3 p-3">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-2 font-medium break-words">
            {p.name}
            {p.stoppedAt && (
              <Badge tone="warning">
                {p.stoppedByHost && ofOthers ? "Stopped by the host" : "Stopped"}
              </Badge>
            )}
          </p>
          <p className="text-sm">{whatItMay(p.may, data.areas)}</p>
          <p className="text-xs text-fg-muted">
            {p.projectId && `Only the project ${p.projectName || "that is gone"} · `}
            {p.onlyFrom.length > 0 && `Only from ${p.onlyFrom.join(", ")} · `}
            Made by {p.madeBy || "somebody who is gone"} on {formatTime(p.madeAt)}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {p.may.some((m) => m.area === soldElsewhere) && (
            <Button
              aria-expanded={sells}
              aria-label={`What it sells: ${p.name}`}
              onClick={() => setSells(!sells)}
            >
              What it sells
            </Button>
          )}
          <Button aria-label={`Change…: ${p.name}`} onClick={() => setOpen("change")}>
            Change…
          </Button>
          <Button
            busy={busy === "stop"}
            disabled={busy !== ""}
            aria-label={`${p.stoppedAt ? "Let it go on" : "Stop it"}: ${p.name}`}
            onClick={() =>
              void run("stop", () =>
                p.stoppedAt
                  ? programs.letProgramGoOn({ id: p.id })
                  : programs.stopProgram({ id: p.id }),
              )
            }
          >
            {p.stoppedAt ? "Let it go on" : "Stop it"}
          </Button>
          <Button aria-label={`Remove…: ${p.name}`} onClick={() => setOpen("remove")}>
            Remove…
          </Button>
        </div>
      </div>
      {wrong.length > 0 && (
        <Notice tone="warning">
          {wrong.map((w) => (
            <p key={w}>{w}</p>
          ))}
        </Notice>
      )}
      {sells && <Sold program={p} />}
      {p.keys.length > 0 && (
        <ul aria-label={`Keys of ${p.name}`} className="flex flex-col gap-2">
          {p.keys.map((k) => (
            <KeyRow
              key={k.id}
              of={k}
              busy={busy === k.id}
              disabled={busy !== ""}
              onEnd={() => void run(k.id, () => programs.endKey({ id: p.id, keyId: k.id }))}
            />
          ))}
        </ul>
      )}
      {open !== "key" && open !== "remove" && p.keys.length < 2 && (
        <div>
          <Button size="sm" aria-label={`${another}: ${p.name}`} onClick={() => setOpen("key")}>
            {another}
          </Button>
        </div>
      )}
      {open === "key" && (
        <div className="flex flex-wrap items-end gap-3">
          <SelectField
            label="The new key is good for"
            value={life}
            onChange={(e) => setLife(e.target.value)}
          >
            {lives.map((l) => (
              <option key={l.value} value={l.value}>
                {l.label}
              </option>
            ))}
          </SelectField>
          <Button
            variant="primary"
            busy={busy === "key"}
            disabled={busy !== ""}
            onClick={() =>
              void run("key", async () => {
                const res = await programs.addKey({ id: p.id, keyLife: lifeOf(life) });
                onMade({ program: p.name, key: res.key });
              }).then((ok) => ok && setOpen(undefined))
            }
          >
            Make the key
          </Button>
          <Button onClick={() => setOpen(undefined)}>Cancel</Button>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {open === "remove" && (
        <Notice tone="warning">
          <div className="flex flex-col gap-3">
            <p>
              Its keys end at once, and for good. The audit log keeps what it did.
              {p.may.some((m) => m.area === soldElsewhere) &&
                " The projects that it sells stay as they are, and you look after them again."}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                busy={busy === "remove"}
                onClick={() => void run("remove", () => programs.removeProgram({ id: p.id }))}
              >
                Remove {p.name}
              </Button>
              <Button onClick={() => setOpen(undefined)}>Keep it</Button>
            </div>
          </div>
        </Notice>
      )}
    </li>
  );
}

function KeyRow({
  of: k,
  busy,
  disabled,
  onEnd,
}: {
  of: ProgramKey;
  busy: boolean;
  disabled: boolean;
  onEnd: () => void;
}) {
  return (
    <li className="flex flex-wrap items-center gap-3 text-sm">
      <p className="min-w-0 flex-1">
        The key that ends in <span className="font-mono">{k.ending}</span>
        <span className="block text-xs text-fg-muted">
          {k.usedAt
            ? `Used last on ${formatTime(k.usedAt)}${k.usedFrom ? ` from ${k.usedFrom}` : ""}`
            : "Not used yet"}{" "}
          · {k.endsAt ? `Good until ${formatTime(k.endsAt)}` : "Has no end"}
        </span>
      </p>
      <Button
        size="sm"
        busy={busy}
        disabled={disabled}
        aria-label={`End it: the key that ends in ${k.ending}`}
        onClick={onEnd}
      >
        End it
      </Button>
    </li>
  );
}

/** Whether the host's customers can have programs. */
export function CustomersPrograms() {
  const transport = useTransport();
  const { data, refetch } = useQuery(ProgramService.method.listPrograms, { customerId: "" });
  const { busy, error, run } = useAction(refetch);
  if (!data) return null;
  return (
    <Card title="Programs of your customers">
      <div className="flex flex-col gap-3">
        <Switch
          label="Your customers can make programs, too"
          hint="Their owners do, for their own projects and bills and nothing else, and resellers for what they look after. You see and stop them on the customer's page. Turned off, those that they have do nothing."
          checked={data.customersCan}
          disabled={busy !== ""}
          onChange={(can) =>
            void run("set", () =>
              createClient(ProgramService, transport).setCustomersPrograms({ can }),
            )
          }
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}
