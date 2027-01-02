// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListProgramsResponse,
  type ProgramKey,
  type ProgramOfOthers,
  ProgramService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Dialog,
  Menu,
  MenuItem,
  Notice,
  Rule,
  Rules,
  SelectField,
  Skeleton,
  Switch,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ChevronDown, KeyRound } from "lucide-react";
import { useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { soldElsewhere, troubles, whatItMay } from "../../lib/programs.ts";
import { useSide } from "../../lib/side.tsx";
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
  const { staff } = useSide();
  const heading = useId();
  const { busy, error: failed, run } = useAction(refetch);
  const [making, setMaking] = useState(false);
  const [made, setMade] = useState<Made>();
  const off = !!data && ofOthers && !data.customersCan;
  return (
    <section aria-labelledby={heading} className="flex flex-col gap-2.5">
      <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <div className="max-w-2xl min-w-0">
          <h2 id={heading} className="text-xl font-semibold [overflow-wrap:anywhere]">
            {title}
          </h2>
          <p className="text-sm text-fg-muted">
            {intro}{" "}
            <Link
              to={own ? "/panel/programs/interface" : "/console/programs/interface"}
              className="underline underline-offset-4"
            >
              What programs can call
            </Link>
          </p>
        </div>
        {data && !off && (
          <Button disabled={data.programs.length >= data.most} onClick={() => setMaking(true)}>
            <KeyRound aria-hidden size={14} />
            Make a program…
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <Skeleton className="h-20" />}
      {off && (
        <Notice tone="info">
          {staff && !own ? "You have" : "Your host has"} turned off programs for{" "}
          {staff && !own ? "your" : "its"} customers.
          {data.programs.length > 0 && " Those that are here do nothing."}
        </Notice>
      )}
      {data && !off && data.programs.length === 0 && (
        <p className="text-fg-muted">There is none yet.</p>
      )}
      {data && data.programs.length > 0 && (
        <ul
          aria-label={title}
          className="divide-y divide-line rounded-xl border border-line bg-surface px-4 text-sm sm:px-5"
        >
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
      {data && (
        <Dialog open={making} onOpenChange={setMaking} keep title="Make a program">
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
        </Dialog>
      )}
      <NewKey made={made} url={data?.url ?? ""} onDone={() => setMade(undefined)} />
    </section>
  );
}

/** The key of a program that was made just now, in a window that no click beside it closes. */
function NewKey({
  made,
  url,
  onDone,
}: {
  made: Made | undefined;
  url: string;
  onDone: () => void;
}) {
  return (
    <Dialog
      open={!!made}
      onOpenChange={(now) => !now && onDone()}
      keep
      title={`The key of ${made?.program}`}
      footer={
        <Button variant="primary" onClick={onDone}>
          I have it
        </Button>
      }
    >
      {made && (
        <div className="flex flex-col gap-3 text-sm">
          <p>
            Copy it into the program now: <strong>nobody can read it again</strong>, not even we.
            Send it to nobody by email.
          </p>
          <CopyField label="Key" value={made.key} />
          <CopyField
            label="Command to try it"
            caption="To try it, such as with a list of the projects"
            value={`curl '${url}/projects' -H 'Authorization: Bearer ${made.key}'`}
          />
        </div>
      )}
    </Dialog>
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
  const sellsHere = p.may.some((m) => m.area === soldElsewhere);
  const close = () => setOpen(undefined);
  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1 basis-64">
          <p className="flex flex-wrap items-center gap-2 text-base font-medium break-words">
            <span>{p.name}</span>
            {p.stoppedAt && (
              <Badge tone="warning">
                {p.stoppedByHost && ofOthers ? "Stopped by the host" : "Stopped"}
              </Badge>
            )}
          </p>
          <p>{whatItMay(p.may, data.areas)}</p>
          <p className="text-fg-muted">
            {p.projectId && `Only the project ${p.projectName || "that is gone"} · `}
            {p.onlyFrom.length > 0 && `Only from ${p.onlyFrom.join(", ")} · `}
            Made by {p.madeBy || "somebody who is gone"} on {formatTime(p.madeAt)}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button aria-label={`Change…: ${p.name}`} onClick={() => setOpen("change")}>
            Change…
          </Button>
          <Menu
            align="end"
            trigger={
              <Button busy={busy === "stop"} aria-label={`More for ${p.name}`}>
                More
                <ChevronDown aria-hidden size={14} />
              </Button>
            }
          >
            {sellsHere && (
              <MenuItem onSelect={() => setSells(!sells)}>
                {sells ? "Put away what it sells" : "What it sells"}
              </MenuItem>
            )}
            {p.keys.length < 2 && <MenuItem onSelect={() => setOpen("key")}>{another}</MenuItem>}
            <MenuItem
              disabled={busy !== ""}
              onSelect={() =>
                void run("stop", () =>
                  p.stoppedAt
                    ? programs.letProgramGoOn({ id: p.id })
                    : programs.stopProgram({ id: p.id }),
                )
              }
            >
              {p.stoppedAt ? "Let it go on" : "Stop it"}
            </MenuItem>
            <MenuItem danger onSelect={() => setOpen("remove")}>
              Remove…
            </MenuItem>
          </Menu>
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
      {error && !open && <Notice tone="danger">{error}</Notice>}
      <Dialog open={open === "change"} onOpenChange={close} keep title={`Change ${p.name}`}>
        <ProgramForm
          data={data}
          program={p}
          busy={busy !== ""}
          error={error}
          onCancel={close}
          onSave={(w) =>
            void run("change", () =>
              programs.changeProgram({
                id: p.id,
                name: w.name,
                may: w.may,
                onlyFrom: w.onlyFrom,
              }),
            ).then((ok) => ok && close())
          }
        />
      </Dialog>
      <Dialog
        open={open === "key"}
        onOpenChange={close}
        title={`${p.keys.length === 0 ? "A key" : "A second key"} for ${p.name}`}
        description={
          p.keys.length === 0
            ? undefined
            : "Both are good, until you end one of them. So you can change it in the program without a gap."
        }
        footer={
          <>
            <Button onClick={close}>Cancel</Button>
            <Button
              variant="primary"
              busy={busy === "key"}
              disabled={busy !== ""}
              onClick={() =>
                void run("key", async () => {
                  const res = await programs.addKey({ id: p.id, keyLife: lifeOf(life) });
                  onMade({ program: p.name, key: res.key });
                }).then((ok) => ok && close())
              }
            >
              Make the key
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-4">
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
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      </Dialog>
      <Dialog
        open={open === "remove"}
        onOpenChange={close}
        title={`Remove ${p.name}`}
        description={`Its keys end at once, and for good. The log keeps what it did.${sellsHere ? " The projects that it sells stay as they are, and you look after them again." : ""}`}
        footer={
          <>
            <Button onClick={close}>Keep it</Button>
            <Button
              variant="danger"
              busy={busy === "remove"}
              onClick={() => void run("remove", () => programs.removeProgram({ id: p.id }))}
            >
              Remove {p.name}
            </Button>
          </>
        }
      >
        {error && <Notice tone="danger">{error}</Notice>}
      </Dialog>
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
    <Rules label="Programs of your customers">
      <Rule
        name="Programs of your customers"
        holds={data.customersCan ? "They can make some, too" : "They cannot make any"}
        action={
          <Switch
            label="Your customers can make programs, too"
            hideLabel
            checked={data.customersCan}
            disabled={busy !== ""}
            onChange={(can) =>
              void run("set", () =>
                createClient(ProgramService, transport).setCustomersPrograms({ can }),
              )
            }
          />
        }
        below={error && <Notice tone="danger">{error}</Notice>}
      >
        {data.customersCan
          ? "Their owners do, for their own projects and bills and nothing else, and resellers for what they look after. You see and stop them on the customer's page."
          : "Those that they have do nothing."}
      </Rule>
    </Rules>
  );
}
