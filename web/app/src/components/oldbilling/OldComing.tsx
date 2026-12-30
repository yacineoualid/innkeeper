// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  OldClientsShown,
  OldNeedKind,
  type ReadOldMoveResponse,
} from "@innkeeper/api";
import {
  Button,
  Card,
  Checkbox,
  ChoiceGroup,
  Dialog,
  DialogClose,
  Field,
  Notice,
  SelectField,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";

/** The names of those who are chosen, by their numbers. */
type Chosen = ReadonlyMap<bigint, string>;

/** Who comes next: some, or all who can. */
export function OldComing({
  data,
  onTry,
  onChange,
}: {
  data: ReadOldMoveResponse;
  onTry: () => void;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const [who, setWho] = useState<"some" | "all">("some");
  const [chosen, setChosen] = useState<Chosen>(new Map());
  const [brandId, setBrandId] = useState("");
  const [compared, setCompared] = useState(false);
  const [asking, setAsking] = useState(false);
  // How often somebody came: then one looks for others.
  const [times, setTimes] = useState(0);
  const strange = data.needs.some((n) => n.kind === OldNeedKind.KNOWN && !n.done);
  const open = data.needs.some((n) => n.kind !== OldNeedKind.KNOWN && !n.done);
  const all = who === "all";
  const n = all ? data.ready : chosen.size;
  const undecided = data.undecided > 0 && (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <p className="text-sm">
        Of {data.undecided === 1 ? "1 client" : `${data.undecided} clients`} something is to be
        decided, or their server has not moved yet. They stay until then.
      </p>
      <Button size="sm" onClick={onTry}>
        Show them
      </Button>
    </div>
  );
  return (
    <Card
      title="Who comes"
      description="First one whom you know. Look at everything they have here. Then ten, then all."
    >
      <div className="flex flex-col gap-4">
        {data.allSoon > 0 && (
          <Notice
            tone="warning"
            title={
              data.allSoon === 1
                ? "1 domain ends within 30 days"
                : `${data.allSoon} domains end within 30 days`
            }
          >
            <p>Nobody renews them as long as neither WHMCS nor Innkeeper does.</p>
            <ul aria-label="Domains that end soon" className="list-disc pl-5">
              {data.soon.map((s) => (
                <li key={s.domain} className="break-words">
                  {s.domain} of {s.name}, on {s.endsAt && formatDate(s.endsAt)}
                </li>
              ))}
            </ul>
            {data.allSoon > data.soon.length && <p>These are the first ones.</p>}
            {!open && (
              <Button
                size="sm"
                className="mt-2"
                onClick={() => {
                  setWho("some");
                  setChosen(
                    new Map([...chosen, ...data.soon.map((s) => [s.number, s.name] as const)]),
                  );
                }}
              >
                Choose these clients
              </Button>
            )}
          </Notice>
        )}
        {open ? (
          <p className="text-fg-muted text-sm">
            As soon as all of the above is done, you say here who comes.
          </p>
        ) : data.ready === 0 ? (
          <p className="text-fg-muted text-sm">
            {data.waiting > 0
              ? "All who can come are on their way."
              : "Nobody is left who can come."}
          </p>
        ) : (
          <>
            <ChoiceGroup
              legend="Who comes now"
              name="who"
              layout="grid"
              choices={[
                { value: "some", label: "Those whom I choose" },
                {
                  value: "all",
                  label:
                    data.ready === 1 ? "The one who can come" : `All ${data.ready} who can come`,
                },
              ]}
              value={who}
              onChange={setWho}
            />
            {!all && <Choose key={times} chosen={chosen} onChosen={setChosen} />}
            {data.brands.length > 1 && (
              <SelectField
                label="The brand of new customers"
                hint="Its name stands on their panel and in their emails."
                value={brandId || data.brands[0]?.id}
                onChange={(e) => setBrandId(e.target.value)}
              >
                {data.brands.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.host ? `${b.name}, ${b.host}` : b.name}
                  </option>
                ))}
              </SelectField>
            )}
            {data.renewalsOn && (
              <Notice tone="info">
                Innkeeper writes this firm's bills by itself already. So whoever comes gets their
                next bill from it, some days before it is due.
              </Notice>
            )}
            {strange && (
              <Checkbox
                label="I have compared the sums, and they are right"
                hint="Innkeeper does not understand how WHMCS reckons in this installation."
                checked={compared}
                onChange={(e) => setCompared(e.target.checked)}
              />
            )}
            <div>
              <Button
                variant="primary"
                disabled={n === 0 || (strange && !compared)}
                onClick={() => setAsking(true)}
              >
                {n === 1 ? "Bring this client…" : n === 0 ? "Bring them…" : `Bring ${n} clients…`}
              </Button>
            </div>
          </>
        )}
        {undecided}
      </div>
      {asking && (
        <Bring
          n={n}
          onBring={() =>
            client.moveOldClients({
              numbers: all ? [] : [...chosen.keys()],
              all,
              brandId,
              evenSo: strange && compared,
            })
          }
          onChange={onChange}
          onClose={(came) => {
            setAsking(false);
            if (!came) return;
            setChosen(new Map());
            setTimes(times + 1);
          }}
        />
      )}
    </Card>
  );
}

/** Asks once more, as this counts. */
function Bring({
  n,
  onBring,
  onChange,
  onClose,
}: {
  n: number;
  onBring: () => Promise<unknown>;
  onChange: () => Promise<unknown>;
  onClose: (came: boolean) => void;
}) {
  const { busy, error, run } = useAction(onChange);
  return (
    <Dialog
      open
      onOpenChange={() => onClose(false)}
      title={n === 1 ? "Bring this client here?" : `Bring ${n} clients here?`}
      description="Their contracts, what they owe and what they have come here, with their domains. From then on, Innkeeper bills them. No email goes out. As long as nothing has happened here, each can go back."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap justify-end gap-3">
          <DialogClose asChild>
            <Button>Not yet</Button>
          </DialogClose>
          <Button
            variant="primary"
            busy={busy === "bring"}
            onClick={() => void run("bring", onBring).then((ok) => ok && onClose(true))}
          >
            {n === 1 ? "Bring them" : `Bring all ${n}`}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}

/** Finds clients who can come, and keeps those who are chosen. */
function Choose({ chosen, onChosen }: { chosen: Chosen; onChosen: (chosen: Chosen) => void }) {
  const [text, setText] = useState("");
  const search = useDebounced(text.trim(), 300);
  const { data, error } = useQuery(
    OldBillingService.method.listOldClients,
    { shown: OldClientsShown.READY, search },
    { placeholderData: keepPreviousData },
  );
  const choose = (number: bigint, name: string, on: boolean) => {
    const next = new Map(chosen);
    if (on) next.set(number, name);
    else next.delete(number);
    onChosen(next);
  };
  const listed = data?.clients ?? [];
  const others = [...chosen].filter(([n]) => !listed.some((c) => c.number === n));
  const nameOf = (name: string, n: bigint) => name || `Client ${n}`;
  return (
    <div className="flex flex-col gap-3">
      <Field
        label="Find a client who can come"
        type="search"
        placeholder="Name, email address, domain or number"
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      <fieldset className="flex max-h-72 flex-col gap-3 overflow-y-auto rounded-md border border-line p-3">
        <legend className="sr-only">Clients who can come</legend>
        {others.map(([n, name]) => (
          <Checkbox
            key={String(n)}
            label={nameOf(name, n)}
            hint={`Client ${n}`}
            checked
            onChange={() => choose(n, name, false)}
          />
        ))}
        {listed.map((c) => (
          <Checkbox
            key={String(c.number)}
            label={nameOf(c.name, c.number)}
            hint={`Client ${c.number}${c.email ? `, ${c.email}` : ""}`}
            checked={chosen.has(c.number)}
            onChange={(e) => choose(c.number, c.name, e.target.checked)}
          />
        ))}
        {data && listed.length === 0 && (
          <p className="text-fg-muted text-sm">Nobody who can come is found by that.</p>
        )}
        {data && data.all > listed.length && (
          <p className="text-fg-muted text-sm">{data.all} can come. Search to find the others.</p>
        )}
      </fieldset>
    </div>
  );
}
