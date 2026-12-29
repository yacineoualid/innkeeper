// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AccountState,
  DomainRenewal,
  EndingService,
  HostingService,
  type OwnDomain,
  OwnDomainService,
  OwnDomainState,
} from "@innkeeper/api";
import { Button, ChoiceGroup, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { type Came, forEach } from "../../lib/each.ts";
import { formatDate } from "../../lib/format.ts";
import { howMany } from "../../lib/resellers.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { Tick, TickAll } from "./Chosen.tsx";
import { serversOf } from "./target.ts";

type What = "lead" | "lock" | "unlock" | "end" | "renew";

const whats: { value: What; label: string; hint: string }[] = [
  {
    value: "lead",
    label: "Have them lead elsewhere",
    hint: "To other name servers, or to a project here.",
  },
  { value: "lock", label: "Lock them", hint: "Nobody can move them to another registrar." },
  { value: "unlock", label: "Unlock them", hint: "For a move to another registrar." },
  { value: "end", label: "Do not renew them", hint: "They run out at the end of their year." },
  { value: "renew", label: "Renew them after all", hint: "For those that are to run out." },
];

/** Whether it makes a difference for a domain. */
const fits: Record<What, (d: OwnDomain) => boolean> = {
  lead: (d) => !d.to,
  lock: (d) => d.lockable && !d.locked,
  unlock: (d) => d.lockable && d.locked,
  end: (d) => d.subscriptionId !== "" && d.renewal === DomainRenewal.RENEWS,
  renew: (d) => d.subscriptionId !== "" && d.renewal === DomainRenewal.ENDS,
};

const none: Record<What, string> = {
  lead: "None of them can lead elsewhere now.",
  lock: "All of them are locked, or cannot be.",
  unlock: "None of them is locked.",
  end: "None of them is renewed.",
  renew: "None of them is to run out.",
};

/** Those of a customer's domains with which something can be done. */
export const those = (all: OwnDomain[]) =>
  all.filter((d) => d.state === OwnDomainState.THERE && !d.goesBackAt);

/** Does the same with several domains that a customer has registered (ADR-0068, decision 23). */
export function ManyOwn({
  customerId,
  domains,
  onDone,
  onClose,
}: {
  customerId: string;
  domains: OwnDomain[];
  onDone: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const own = createClient(OwnDomainService, transport);
  const ending = createClient(EndingService, transport);
  const queries = useQueryClient();
  const stepUp = useStepUp();
  const projects = useQuery(HostingService.method.listAccounts, {}).data?.accounts.filter(
    (a) => a.customerId === customerId && !a.suspension && a.state !== AccountState.REMOVING,
  );
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [what, setWhat] = useState<What>("lead");
  const [projectId, setProjectId] = useState("");
  const [servers, setServers] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState<{ done: number; of: number }>();
  const [came, setCame] = useState<Came<OwnDomain, unknown>[]>();
  const all = domains.filter((d) => chosen.has(d.id));
  const theirs = all.filter(fits[what]);
  const runsOut = theirs.map((d) => d.endsAt).filter((t) => t !== undefined);

  function act(d: OwnDomain): Promise<unknown> {
    const which = { customerId, id: d.id };
    const contract = { customerId, subscriptionId: d.subscriptionId };
    switch (what) {
      case "lead":
        return own.leadOwnDomain({
          ...which,
          projectId,
          nameServers: projectId === "" ? serversOf(servers) : [],
        });
      case "lock":
      case "unlock":
        return own.lockOwnDomain({ ...which, locked: what === "lock" });
      case "end":
        return ending.planEnding(contract);
      case "renew":
        return ending.takeBackEnding(contract);
    }
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    setCame(undefined);
    if (all.length === 0) return setError("Choose domains first.");
    if (theirs.length === 0) return setError(none[what]);
    if (what === "lead" && projectId === "" && serversOf(servers).length < 2) {
      return setError("Enter two name servers or more.");
    }
    setError(undefined);
    setBusy({ done: 0, of: theirs.length });
    try {
      const out = await forEach(
        theirs,
        (d) => stepUp(() => act(d)),
        (done) => setBusy({ done, of: theirs.length }),
        // Each asks the registrar, who does not like many at once.
        2,
      );
      setCame(out);
      setChosen(new Set(out.filter((o) => o.problem !== undefined).map((o) => o.item.id)));
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) throw e;
    } finally {
      setBusy(undefined);
      await queries.invalidateQueries({ refetchType: "none" });
      await onDone();
    }
  }
  const bad = came?.filter((c) => c.problem !== undefined) ?? [];
  const good = (came?.length ?? 0) - bad.length;
  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label="Several domains at once"
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <TickAll ids={domains.map((d) => d.id)} chosen={chosen} onChoose={setChosen} />
      <ul aria-label="Which domains" className="flex max-h-80 flex-col gap-2 overflow-y-auto">
        {domains.map((d) => (
          <li key={d.id} className="flex items-start gap-3">
            <Tick label={`Choose ${d.name}`} id={d.id} chosen={chosen} onChoose={setChosen} />
            <span className="min-w-0 text-sm break-all">{d.name}</span>
          </li>
        ))}
      </ul>
      <ChoiceGroup
        legend="What to do"
        name={`what-${customerId}`}
        layout="grid"
        choices={whats}
        value={what}
        onChange={(w) => {
          setError(undefined);
          setCame(undefined);
          setWhat(w);
        }}
      />
      {what === "lead" && (
        <>
          <SelectField
            label="Where to"
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
          >
            <option value="">Name servers elsewhere</option>
            {projects?.map((p) => (
              <option key={p.id} value={p.id}>
                The project {p.name}
              </option>
            ))}
          </SelectField>
          {projectId === "" && (
            <TextArea
              label="Name servers"
              hint="Two to six, one in each line."
              rows={3}
              value={servers}
              onChange={(e) => setServers(e.target.value)}
              spellCheck={false}
            />
          )}
        </>
      )}
      {what === "end" && theirs.length > 0 && (
        <Notice tone="warning">
          The contracts for {howMany(theirs.length, "domain", "domains")} end.{" "}
          {runsOut.length > 0 &&
            `The first runs out on ${formatDate(runsOut.reduce((a, b) => (a.seconds < b.seconds ? a : b)))}. `}
          Then its site and mail stop working there, and later anybody can register it. You can take
          it back until then.
        </Notice>
      )}
      {all.length > theirs.length && theirs.length > 0 && (
        <p className="text-sm break-words text-fg-muted">
          It makes no difference for{" "}
          {all
            .filter((d) => !fits[what](d))
            .map((d) => d.name)
            .join(", ")}
          .
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {busy && (
        <p role="status">
          {busy.done} of {busy.of} done…
        </p>
      )}
      {good > 0 && (
        <Notice tone="success">
          <p role="status">
            {howMany(good, "domain", "domains")}: done.{" "}
            {what === "lead" && "It can take up to two days until everybody in the world has it."}
          </p>
        </Notice>
      )}
      {bad.length > 0 && (
        <Notice tone="warning" title="This did not work">
          <ul className="list-disc ps-5">
            {bad.map((c) => (
              <li key={c.item.id} className="break-words">
                {c.item.name}: {c.problem}
              </li>
            ))}
          </ul>
        </Notice>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant={what === "end" ? "danger" : "primary"} busy={!!busy}>
          {theirs.length > 0 ? `Do it for ${howMany(theirs.length, "domain", "domains")}` : "Do it"}
        </Button>
        <Button onClick={onClose} disabled={!!busy}>
          Close
        </Button>
      </div>
    </form>
  );
}
