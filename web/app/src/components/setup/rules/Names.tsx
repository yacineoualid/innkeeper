// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CopyKey,
  type DnsServer,
  type NameServer,
  type NameServerCopy,
  NameServerService,
  Nameservers,
  type Setup,
} from "@innkeeper/api";
import { Badge, Button, Dialog, Field, Notice, Rule } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { listed, settingNames } from "../../../lib/settings.ts";
import { panelAddress } from "../../../lib/setup.ts";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import { CopyField } from "../../panel/CopyField.tsx";
import { useStepUp } from "../../StepUp.tsx";
import { AddressFields, ContactField, DnsFields } from "../Fields.tsx";
import { Change } from "./Change.tsx";

/** Where the panel is, which the installer decides, and how to change it. */
export function PanelAddress({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const host = setup.answers?.identity?.panelDomain ?? "";
  const kind = panelAddress(host);
  const [open, setOpen] = useState(false);
  return (
    <Rule
      name={settingNames.panel[0]}
      holds={kind === "none" ? "It has no address" : host}
      action={
        canManage && (
          <Button onClick={() => setOpen(true)}>
            {kind === "own" ? "Show how to change it…" : "Give it one of yours…"}
          </Button>
        )
      }
    >
      {
        {
          own: "Passkeys belong to this address. Only the installer changes it.",
          free: "A name of the free service sslip.io, which Innkeeper does not run. One of your own is best given now: at a new address, everybody needs a new passkey.",
          none: "You reach it through an SSH tunnel. Passkeys that are made there do not work at an address later, so it is best given one now.",
        }[kind]
      }
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title="An address for the panel"
        description="Only the installer changes it, on the server itself."
        footer={<Button onClick={() => setOpen(false)}>Done</Button>}
      >
        <div className="flex flex-col gap-4 text-sm">
          <p>
            First add a DNS record for the name, such as panel.example.com, that leads to this
            server. Then run the installer there again:
          </p>
          <CopyField
            label="Command for the address"
            value="sudo bash install.sh --domain panel.example.com"
          />
          <p>
            Passkeys belong to an address.{" "}
            {kind === "own" && "The ones of today do not work at the new one: "}
            Everybody makes a new one there, with a link that you send them.
          </p>
        </div>
      </Dialog>
    </Rule>
  );
}

/** Where the internet reaches this server, and whom the authority for certificates may write to. */
export function OwnAddress({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const id = setup.answers?.identity;
  const all = [id?.publicIpv4, id?.publicIpv6].filter((a): a is string => !!a);
  const [name] = settingNames.address;
  return (
    <Rule
      name={name}
      holds={all.length > 0 ? listed(all) : "Not known"}
      action={
        canManage && (
          <Change setup={setup} name={name} description="They are what people enter in their DNS.">
            {(f) => <AddressFields {...f} />}
          </Change>
        )
      }
    >
      {id?.hostname ? `Its name is ${id.hostname}. ` : ""}
      People enter these in their DNS, and Innkeeper says so to them.
    </Rule>
  );
}

export function Contact({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const [name] = settingNames.contact;
  return (
    <Rule
      name={name}
      holds={setup.answers?.identity?.acmeEmail || "Nobody"}
      action={
        canManage && (
          <Change setup={setup} name={name}>
            {(f) => <ContactField {...f} />}
          </Change>
        )
      }
    >
      Let's Encrypt can write there. When a certificate runs out, Innkeeper tells you itself.
    </Rule>
  );
}

/** Whether the installation answers for its domains, by which names, and whether these lead where they should. */
export function NameServers({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const id = setup.answers?.identity;
  const own = id?.nameservers === Nameservers.OWN;
  const { data, error } = useQuery(NameServerService.method.getNameServers, {}, { enabled: own });
  const [name] = settingNames.nameServers;
  const names = data?.names ?? [];
  const wrong = names.filter((n) => !n.leadsThere);
  return (
    <Rule
      name={name}
      holds={
        own ? listed(id.nameserverNames) || "None yet" : "Your domains have their DNS elsewhere"
      }
      action={
        canManage && (
          <Change
            setup={setup}
            name={name}
            description="Who answers when somebody looks for one of your domains."
          >
            {(f) => <DnsFields {...f} />}
          </Change>
        )
      }
      below={
        own &&
        (error ? (
          <Notice tone="danger">{errorMessage(error)}</Notice>
        ) : wrong.length > 0 ? (
          <ul aria-label="Names that do not lead there" className="divide-y divide-line">
            {wrong.map((n) => (
              <Wrong key={n.name} name={n} />
            ))}
          </ul>
        ) : (
          data?.oneAddress && (
            <Notice tone="info" title="All names lead to one server">
              Most registries take that, but some do not, such as that of .de. And while the server
              is down, nobody finds the domains. A second small server for DNS alone helps with
              both, as does a name server elsewhere that copies them.
            </Notice>
          )
        ))
      }
    >
      {own ? (
        <>
          {names.length > 0 && wrong.length === 0 && `${whose(names)} `}
          Your customers enter them where their domain is registered.
        </>
      ) : (
        "The panel says which records to enter there."
      )}
    </Rule>
  );
}

const whose = (names: NameServer[]) => {
  const servers = [...new Set(names.map((n) => n.nodeName))];
  return servers.length === 1
    ? `${names.length === 2 ? "Both" : "All"} lead to ${servers[0]}.`
    : `${listed(names.map((n) => `${n.name.split(".")[0]} leads to ${n.nodeName}`))}.`;
};

/** A name that does not lead to its server, and what to enter for it. */
function Wrong({ name: n }: { name: NameServer }) {
  return (
    <li className="flex flex-col gap-1 py-3 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium break-all">{n.name}</span>
        <Badge tone="danger">{n.found.length > 0 ? "Leads elsewhere" : "Not found"}</Badge>
      </div>
      <p>
        {n.addresses.length === 0
          ? "No server with a known address goes by this name."
          : `${n.found.length > 0 ? `It leads to ${listed(n.found)} now. ` : ""}Enter ${listed(n.addresses)} for it, where the DNS of its domain is. If that is here, enter it where the domain is registered, as a host or “glue” record.`}
      </p>
      {n.nodeName && <p className="text-fg-muted">It is for {n.nodeName}.</p>}
    </li>
  );
}

/** Where the internet reaches the other servers that answer for the domains. */
export function OtherAddresses({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const own = setup.answers?.identity?.nameservers === Nameservers.OWN;
  const { data, refetch } = useQuery(NameServerService.method.getNameServers, {}, { enabled: own });
  // The one with the panel is in the answers of the setup.
  return data?.servers
    .filter((s) => !s.inSetup)
    .map((s) => <OtherAddress key={s.nodeId} server={s} canManage={canManage} onSaved={refetch} />);
}

function OtherAddress({
  server: s,
  canManage,
  onSaved,
}: {
  server: DnsServer;
  canManage: boolean;
  onSaved: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const form = useId();
  const [open, setOpen] = useState(false);
  const [ipv4, setIpv4] = useState(s.publicIpv4);
  const [ipv6, setIpv6] = useState(s.publicIpv6);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const all = [s.publicIpv4, s.publicIpv6].filter(Boolean);
  const name = `Addresses of ${s.name}`;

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
    <Rule
      name={name}
      holds={all.length > 0 ? listed(all) : "Not known"}
      action={
        canManage && (
          <Button aria-label={`Change… ${name}`} onClick={() => setOpen(true)}>
            Change…
          </Button>
        )
      }
    >
      {!s.online && "It does not answer now. "}
      {!s.nameless
        ? "It answers for your domains, too."
        : all.length > 0
          ? "It has all domains, but none of the names of your name servers is its. Add another name there."
          : "It has no address that others can reach, as far as it knows. Enter the one that it has from outside, or none of the names becomes its."}
      <Dialog
        open={open}
        onOpenChange={(now) => !busy && setOpen(now)}
        title={name}
        footer={
          <>
            <Button disabled={busy} onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy}>
              Save
            </Button>
          </>
        }
      >
        <form id={form} aria-label={name} onSubmit={save} className="flex flex-col gap-4">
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
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      </Dialog>
    </Rule>
  );
}

/** Name servers elsewhere that copy all domains (ADR-0036, decision 21). */
export function Copies({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const own = setup.answers?.identity?.nameservers === Nameservers.OWN;
  const { data, refetch } = useQuery(NameServerService.method.getNameServers, {}, { enabled: own });
  const transport = useTransport();
  const stepUp = useStepUp();
  const form = useId();
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [addresses, setAddresses] = useState("");
  const [shown, setShown] = useState<{ name: string; key: CopyKey }>();
  const [removing, setRemoving] = useState<NameServerCopy>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const service = createClient(NameServerService, transport);
  if (!own || !data) return null;
  const { copies } = data;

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
      await refetch();
      if (res.copy && res.key) setShown({ name: res.copy.name, key: res.key });
      setAdding(false);
      setName("");
      setAddresses("");
    });
  const window = adding || removing !== undefined;

  return (
    <Rule
      name={settingNames.copies[0]}
      holds={
        copies.length > 0
          ? `${listed(copies.map((c) => c.name))} ${copies.length === 1 ? "has" : "have"} a copy`
          : "Nobody else has your domains"
      }
      action={canManage && <Button onClick={() => setAdding(true)}>Add one…</Button>}
      below={
        (copies.length > 0 || (error && !window)) && (
          <div className="flex flex-col gap-3">
            {copies.length > 0 && (
              <ul aria-label="Copies" className="divide-y divide-line">
                {copies.map((c) => (
                  <li
                    key={c.id}
                    className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
                  >
                    <div>
                      <p className="font-medium break-all">{c.name}</p>
                      <p className="text-fg-muted break-all">{c.addresses.join(", ")}</p>
                    </div>
                    {canManage && (
                      <div className="flex flex-wrap gap-2">
                        <Button
                          size="sm"
                          disabled={busy}
                          aria-label={`Show the key… ${c.name}`}
                          onClick={() =>
                            void run(async () => {
                              const res = await stepUp(() => service.showCopyKey({ id: c.id }));
                              if (res.key) setShown({ name: c.name, key: res.key });
                            })
                          }
                        >
                          Show the key…
                        </Button>
                        <Button
                          size="sm"
                          disabled={busy}
                          aria-label={`Remove… ${c.name}`}
                          onClick={() => setRemoving(c)}
                        >
                          Remove…
                        </Button>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            )}
            {error && !window && <Notice tone="danger">{error}</Notice>}
          </div>
        )
      }
    >
      One that is not yours can copy all domains, with a key, and answer for them, too.
      <Dialog
        open={adding}
        onOpenChange={(now) => !busy && setAdding(now)}
        keep
        title="A name server elsewhere"
        description="Each domain is entered there by hand."
        footer={
          <>
            <Button disabled={busy} onClick={() => setAdding(false)}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy}>
              Add it and make a key
            </Button>
          </>
        }
      >
        <form
          id={form}
          aria-label="A name server elsewhere"
          onSubmit={(e) => {
            e.preventDefault();
            void add();
          }}
          className="flex flex-col gap-4"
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
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      </Dialog>
      <Dialog
        open={shown !== undefined}
        onOpenChange={(now) => !now && setShown(undefined)}
        keep
        title={`For ${shown?.name}`}
        description="Enter this there, for copying and for the notices of changes. With the key, one can read all your domains' records, but change nothing."
        footer={<Button onClick={() => setShown(undefined)}>Done</Button>}
      >
        {shown && <Key value={shown.key} />}
      </Dialog>
      <Dialog
        open={removing !== undefined}
        onOpenChange={(now) => !now && !busy && setRemoving(undefined)}
        title={`Remove ${removing?.name}`}
        description="First take it away from your domains where they are registered. From now on it gets no changes, and after two weeks it answers no more."
        footer={
          <>
            <Button disabled={busy} onClick={() => setRemoving(undefined)}>
              Keep it
            </Button>
            <Button
              variant="danger"
              busy={busy}
              onClick={() =>
                void run(async () => {
                  await stepUp(() => service.removeCopy({ id: removing?.id ?? "" }));
                  await refetch();
                  setRemoving(undefined);
                })
              }
            >
              Remove {removing?.name}
            </Button>
          </>
        }
      >
        {error && <Notice tone="danger">{error}</Notice>}
      </Dialog>
    </Rule>
  );
}

/** What the one elsewhere has to be told. */
function Key({ value: k }: { value: CopyKey }) {
  return (
    <dl className="flex flex-col gap-3 text-sm">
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
  );
}
