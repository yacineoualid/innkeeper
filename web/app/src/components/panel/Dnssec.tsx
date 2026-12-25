// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Dnssec, DnssecState, type Zone, ZoneService, ZoneUse } from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { describeDnssec } from "../../lib/zones.ts";
import { useStepUp } from "../StepUp.tsx";
import { CopyField } from "./CopyField.tsx";

/** Signing a domain, and what its registrar has to know (ADR-0036, decisions 22 and 23). */
export function DnssecCard({
  zone: z,
  canManage,
  onChange,
}: {
  zone: Zone;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const d = z.dnssec;
  if (!d) return null;
  const used = z.use === ZoneUse.USED || z.use === ZoneUse.PARTLY;
  const state = describeDnssec(d.state);
  const signed = d.ds !== "";

  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const zones = createClient(ZoneService, transport);
  const turnOn = () => void run(() => zones.signZone({ zoneId: z.id }));
  const turnOff = () => void run(() => stepUp(() => zones.unsignZone({ zoneId: z.id })));

  return (
    <Card title="DNSSEC" actions={<Badge tone={state.tone}>{state.label}</Badge>}>
      <div className="flex flex-col gap-4">
        {d.state === DnssecState.OFF && (
          <>
            <p>
              With signatures, nobody can lead visitors or mail to a false address on their way
              here. It takes two steps: turn it on here, then enter a line at the registrar. Anybody
              can make a list of all names in a signed domain.
            </p>
            {!used && <p className="text-fg-muted">First let the domain lead here.</p>}
          </>
        )}
        {d.state === DnssecState.WAITING && (
          <>
            <p>
              The domain is signed. It is protected once its registry knows the key, so enter this
              at the registrar, under DNSSEC. Some registries, such as that of .ch, find it by
              themselves within a few days.
            </p>
            <ForRegistrar dnssec={d} />
          </>
        )}
        {d.state === DnssecState.PROTECTED && (
          <p>
            The registry knows the key. Whoever checks signatures takes no false answers for{" "}
            <span className="break-all">{z.name}</span>.
          </p>
        )}
        {d.state === DnssecState.WRONG && <Wrong zone={z} dnssec={d} used={used} />}
        {d.state === DnssecState.LEAVING &&
          (d.safeAt ? (
            <p>
              The registry has forgotten the key. Others may remember it for two days, so the
              signatures stay until {formatTime(d.safeAt)}. Then they go by themselves.
            </p>
          ) : (
            <>
              <p>
                <strong className="font-medium">
                  Have the DS record removed at the registrar.
                </strong>{" "}
                Two days after it is gone, the signatures go by themselves. Until then, everything
                goes on as it is.
              </p>
              <Registry records={d.registry} />
            </>
          ))}
        {canManage && (
          <div className="flex flex-wrap gap-2">
            {d.state === DnssecState.OFF && used && (
              <Button variant="primary" busy={busy} onClick={turnOn}>
                Turn DNSSEC on
              </Button>
            )}
            {d.state === DnssecState.LEAVING && (
              <Button busy={busy} onClick={turnOn}>
                Keep DNSSEC on
              </Button>
            )}
            {signed && d.state !== DnssecState.LEAVING && (
              <Button busy={busy} onClick={turnOff}>
                Turn DNSSEC off
              </Button>
            )}
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** The registry knows of a key that is not the zone's. */
function Wrong({ zone: z, dnssec: d, used }: { zone: Zone; dnssec: Dnssec; used: boolean }) {
  if (!used) {
    return (
      <>
        <Notice tone="warning" title="The registry says that this domain is signed elsewhere">
          Turn DNSSEC off at the present provider, have the DS record removed at the registrar, and
          wait for two days, before you let the domain lead here. Otherwise large parts of the
          internet do not find it any more.
        </Notice>
        <Registry records={d.registry} />
      </>
    );
  }
  return (
    <>
      <Notice tone="danger" title={`Large parts of the internet do not find ${z.name}`}>
        {d.ds
          ? "The registry has another key for it than it is signed with. Enter this at the registrar, in place of what is there."
          : "The registry says that it is signed, and here it is not. Have the DS record removed at the registrar."}
      </Notice>
      <Registry records={d.registry} />
      {d.ds && <ForRegistrar dnssec={d} />}
    </>
  );
}

function Registry({ records }: { records: string[] }) {
  if (records.length === 0) return null;
  return (
    <div className="flex flex-col gap-1">
      <p className="text-fg-muted">The registry has now:</p>
      <ul aria-label="DS records at the registry" className="flex flex-col gap-1">
        {records.map((r) => (
          <li key={r} className="font-mono text-xs break-all">
            {r}
          </li>
        ))}
      </ul>
    </div>
  );
}

/** Registrars ask for a DS record in different ways: each part, all of it, or the key itself. */
function ForRegistrar({ dnssec: d }: { dnssec: Dnssec }) {
  return (
    <div className="flex max-w-xl flex-col gap-3">
      <Part label="Key tag" value={String(d.keyTag)} />
      <Part label="Algorithm" note="ECDSA P-256 with SHA-256" value={String(d.algorithm)} />
      <Part label="Digest type" note="SHA-256" value={String(d.digestType)} />
      <Part label="Digest" value={d.digest} />
      <details>
        <summary className="cursor-pointer underline underline-offset-4">
          The registrar asks for something else
        </summary>
        <div className="flex flex-col gap-3 pt-3">
          <Part label="DS record" value={d.ds} />
          <Part label="DNSKEY record" value={d.dnskey} />
          <Part label="Public key" value={d.dnskey.split(" ").slice(3).join("")} />
          <p className="text-xs text-fg-muted">
            If it asks for flags, they are 257, and the protocol is 3.
          </p>
        </div>
      </details>
    </div>
  );
}

function Part({ label, note, value }: { label: string; note?: string; value: string }) {
  return (
    <div className="flex flex-col gap-1">
      <p className="text-xs text-fg-muted" aria-hidden>
        {label}
        {note && ` (${note})`}
      </p>
      <CopyField label={label} value={value} />
    </div>
  );
}
