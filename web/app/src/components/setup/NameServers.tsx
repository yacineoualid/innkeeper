// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CopyKey,
  type DnsServer,
  type NameServer,
  type NameServerCopy,
  NameServerService,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { useStepUp } from "../StepUp.tsx";

/**
 * The installation's name servers: which server goes by which name, whether the
 * names lead there, and others elsewhere that copy the domains (ADR-0036,
 * decisions 18 to 21).
 */
export function NameServers({ canManage }: { canManage: boolean }) {
  const { data, error, refetch } = useQuery(NameServerService.method.getNameServers);
  if (error) {
    return (
      <Card title="Name servers">
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </Card>
    );
  }
  // Without names of one's own, domains stay where their DNS is.
  if (!data || data.names.length === 0) return null;
  const joined = data.servers.filter((s) => !s.inSetup);
  return (
    <Card
      title="Name servers"
      description="They answer for the domains whose DNS is here. Their names are under Server identity."
    >
      <div className="flex flex-col gap-5">
        <ul aria-label="Names" className="flex flex-col divide-y divide-line">
          {data.names.map((n) => (
            <Name key={n.name} name={n} />
          ))}
        </ul>
        {/* While a name is still to lead to its own server, that comes first. */}
        {data.oneAddress && !data.names.some((n) => !n.leadsThere && n.addresses.length > 0) && (
          <Notice tone="info" title="All names lead to one server">
            Most registries take that, but some do not, such as that of .de. And while the server is
            down, nobody finds the domains. A second small server with the role DNS alone helps with
            both, as does a name server elsewhere that copies them.
          </Notice>
        )}
        {joined.length > 0 && (
          <section aria-label="Other servers" className="flex flex-col gap-3">
            <h3 className="font-medium">Other servers</h3>
            {joined.map((s) => (
              <Server key={s.nodeId} server={s} canManage={canManage} onSaved={refetch} />
            ))}
          </section>
        )}
        <Copies copies={data.copies} canManage={canManage} onChange={refetch} />
      </div>
    </Card>
  );
}

function Name({ name: n }: { name: NameServer }) {
  const state = n.leadsThere
    ? { label: "Leads there", tone: "success" as const }
    : n.found.length > 0
      ? { label: "Leads elsewhere", tone: "danger" as const }
      : { label: "Not found", tone: "danger" as const };
  return (
    <li className="flex flex-col gap-1 py-3 first:pt-0">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium break-all">{n.name}</span>
        <Badge tone={state.tone}>{state.label}</Badge>
      </div>
      {n.nodeName ? (
        <p className="text-fg-muted">
          {n.nodeName}, at <span className="break-all">{n.addresses.join(" and ")}</span>
        </p>
      ) : (
        <p className="text-fg-muted">No server with a known address goes by this name.</p>
      )}
      {!n.leadsThere && n.addresses.length > 0 && (
        <p>
          {n.found.length > 0 && `It leads to ${n.found.join(" and ")} now. `}
          Enter {n.addresses.join(" and ")} for it, where the DNS of its domain is. If that is here,
          enter it at the domain's registrar, as a host or “glue” record.
        </p>
      )}
    </li>
  );
}

/** Where the internet reaches a server that is not in the setup answers. */
function Server({
  server: s,
  canManage,
  onSaved,
}: {
  server: DnsServer;
  canManage: boolean;
  onSaved: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [open, setOpen] = useState(false);
  const [ipv4, setIpv4] = useState(s.publicIpv4);
  const [ipv6, setIpv6] = useState(s.publicIpv6);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const addresses = [s.publicIpv4, s.publicIpv6].filter(Boolean);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(NameServerService, transport).setServerAddresses({
        nodeId: s.nodeId,
        publicIpv4: ipv4,
        publicIpv6: ipv6,
      });
      await onSaved();
      setOpen(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{s.name}</span>
          {!s.online && <Badge tone="danger">Silent</Badge>}
          <span className="text-fg-muted break-all">
            {addresses.length > 0 ? addresses.join(" and ") : "address not known"}
          </span>
        </div>
        {canManage && !open && (
          <Button aria-label={`Change the address of ${s.name}`} onClick={() => setOpen(true)}>
            Change its address
          </Button>
        )}
      </div>
      {s.nameless && (
        <p className="text-fg-muted">
          {addresses.length > 0
            ? "It has all domains, but none of the names is its. Add another name under Server identity."
            : "It has no address that others can reach, as far as it knows. Enter the one that it has from outside, or none of the names becomes its."}
        </p>
      )}
      {open && (
        <form
          aria-label={`Address of ${s.name}`}
          onSubmit={(e) => void save(e)}
          className="flex max-w-xl flex-col gap-3"
        >
          <Field
            label="IPv4 address"
            value={ipv4}
            onChange={(e) => setIpv4(e.target.value)}
            hint="Where the internet reaches it. Empty for the one that the server has itself."
            autoComplete="off"
          />
          <Field
            label="IPv6 address"
            value={ipv6}
            onChange={(e) => setIpv6(e.target.value)}
            autoComplete="off"
          />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              Save
            </Button>
            <Button disabled={busy} onClick={() => setOpen(false)}>
              Cancel
            </Button>
          </div>
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      )}
    </div>
  );
}

/** Name servers elsewhere that copy all domains. */
function Copies({
  copies,
  canManage,
  onChange,
}: {
  copies: NameServerCopy[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [addresses, setAddresses] = useState("");
  const [shown, setShown] = useState<{ id: string; key: CopyKey }>();
  const [removing, setRemoving] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const service = createClient(NameServerService, transport);

  async function run(what: () => Promise<void>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const add = () =>
    run(async () => {
      const res = await stepUp(() =>
        service.addCopy({ name, addresses: addresses.split(/[\s,]+/).filter(Boolean) }),
      );
      await onChange();
      if (res.copy && res.key) setShown({ id: res.copy.id, key: res.key });
      setAdding(false);
      setName("");
      setAddresses("");
    });

  return (
    <section aria-label="Name servers elsewhere" className="flex flex-col gap-3">
      <h3 className="font-medium">Name servers elsewhere</h3>
      <p className="text-fg-muted">
        One that is not yours can copy all domains, with a key, and answer for them too. Each domain
        is entered there by hand.
      </p>
      {copies.length > 0 && (
        <ul aria-label="Copies" className="flex flex-col divide-y divide-line">
          {copies.map((c) => (
            <li key={c.id} className="flex flex-col gap-2 py-3">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <p className="font-medium break-all">{c.name}</p>
                  <p className="text-fg-muted break-all">{c.addresses.join(", ")}</p>
                </div>
                {canManage && (
                  <div className="flex flex-wrap gap-2">
                    {shown?.id !== c.id && (
                      <Button
                        disabled={busy}
                        aria-label={`Show the key of ${c.name}`}
                        onClick={() =>
                          void run(async () => {
                            const res = await stepUp(() => service.showCopyKey({ id: c.id }));
                            if (res.key) setShown({ id: c.id, key: res.key });
                          })
                        }
                      >
                        Show the key
                      </Button>
                    )}
                    {removing !== c.id && (
                      <Button
                        disabled={busy}
                        aria-label={`Remove ${c.name}…`}
                        onClick={() => setRemoving(c.id)}
                      >
                        Remove…
                      </Button>
                    )}
                  </div>
                )}
              </div>
              {shown?.id === c.id && <Key value={shown.key} />}
              {removing === c.id && (
                <Notice
                  tone="warning"
                  action={
                    <div className="flex flex-wrap gap-2">
                      <Button
                        variant="danger"
                        busy={busy}
                        onClick={() =>
                          void run(async () => {
                            await stepUp(() => service.removeCopy({ id: c.id }));
                            await onChange();
                            setRemoving(undefined);
                          })
                        }
                      >
                        Remove {c.name}
                      </Button>
                      <Button disabled={busy} onClick={() => setRemoving(undefined)}>
                        Keep it
                      </Button>
                    </div>
                  }
                >
                  First take it away from your domains at their registrars. From now on it gets no
                  changes, and after two weeks it answers no more.
                </Notice>
              )}
            </li>
          ))}
        </ul>
      )}
      {canManage &&
        (adding ? (
          <form
            aria-label="New name server elsewhere"
            onSubmit={(e) => {
              e.preventDefault();
              void add();
            }}
            className="flex max-w-xl flex-col gap-3"
          >
            <Field
              label="Its name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              hint="Such as ns.provider.example. It goes to the registrars beside the other names."
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="Its addresses"
              value={addresses}
              onChange={(e) => setAddresses(e.target.value)}
              hint="Innkeeper tells them of changes. Your provider calls this NOTIFY."
              autoComplete="off"
              spellCheck={false}
            />
            <div className="flex flex-wrap gap-2">
              <Button type="submit" variant="primary" busy={busy}>
                Add it and make a key
              </Button>
              <Button disabled={busy} onClick={() => setAdding(false)}>
                Cancel
              </Button>
            </div>
          </form>
        ) : (
          <div>
            <Button onClick={() => setAdding(true)}>Add one elsewhere</Button>
          </div>
        ))}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}

/** What the one elsewhere has to be told. */
function Key({ value: k }: { value: CopyKey }) {
  return (
    <div className="flex max-w-xl flex-col gap-3 rounded-lg border border-line p-3">
      <p>
        Enter this there, for copying and for the notices of changes. With the key, one can read all
        your domains' records, but change nothing.
      </p>
      <dl className="flex flex-col gap-3">
        {[
          ["Copy from", k.addresses.join(" ")],
          ["Name of the key", k.name],
          ["Kind of the key", k.algorithm],
          ["Secret", k.secret],
        ].map(([label = "", value = ""]) => (
          <div key={label} className="flex flex-col gap-1">
            <dt className="text-xs text-fg-muted">{label}</dt>
            <dd>
              <CopyField label={label} value={value} />
            </dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
