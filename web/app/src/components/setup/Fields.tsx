// SPDX-License-Identifier: AGPL-3.0-only

import {
  AiProvider,
  BackupTarget,
  Nameservers,
  type Setup,
  type SetupAnswers,
} from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Field, Notice, SelectField } from "@innkeeper/ui";
import { useState } from "react";
import {
  aiProviders,
  backupTargets,
  nameserverChoices,
  needsKey,
  relayPort,
  suggestNameservers,
} from "../../lib/setup.ts";

/** Secrets that were typed; one that is left undefined keeps the stored one. */
export interface SecretsDraft {
  s3SecretKey?: string;
  aiKey?: string;
  smtpPassword?: string;
}

/** What every group of fields gets: the answers that are being changed, and what is stored. */
export interface FieldsProps {
  answers: SetupAnswers;
  update: (change: (a: SetupAnswers) => void) => void;
  setup: Setup;
  secrets: SecretsDraft;
  setSecrets: (s: SecretsDraft) => void;
}

/** The server's full name, and where the internet reaches it. */
export function AddressFields({ answers, update, setup }: FieldsProps) {
  const id = answers.identity;
  if (!id) return null;
  const detected = setup.detected;
  return (
    <>
      <Field
        label="Host name"
        value={id.hostname}
        onChange={(e) =>
          update((a) => {
            if (a.identity) a.identity.hostname = e.target.value;
          })
        }
        hint="Optional: the server's full name, such as host1.example.com."
        autoComplete="off"
      />
      {detected?.behindNat && (
        <Notice tone="warning">
          This server has no public IPv4 address, so it is probably behind NAT. Enter the public
          address that reaches it.
        </Notice>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field
          label="Public IPv4 address"
          value={id.publicIpv4}
          onChange={(e) =>
            update((a) => {
              if (a.identity) a.identity.publicIpv4 = e.target.value;
            })
          }
          inputMode="decimal"
          autoComplete="off"
        />
        <Field
          label="Public IPv6 address"
          value={id.publicIpv6}
          onChange={(e) =>
            update((a) => {
              if (a.identity) a.identity.publicIpv6 = e.target.value;
            })
          }
          autoComplete="off"
        />
      </div>
      {detected && detected.addresses.length > 0 && (
        <p className="text-xs text-fg-muted">
          Detected:{" "}
          {detected.addresses.map((d) => `${d.ip}${d.public ? "" : " (private)"}`).join(", ")}
        </p>
      )}
    </>
  );
}

/** Who answers for the domains, and by which names. */
export function DnsFields({ answers, update }: FieldsProps) {
  const id = answers.identity;
  const [names, setNames] = useState(id?.nameserverNames.join(", ") ?? "");
  if (!id) return null;
  return (
    <>
      <ChoiceGroup
        legend="Who serves DNS for hosted domains?"
        name="nameservers"
        choices={nameserverChoices}
        value={id.nameservers}
        onChange={(v) => {
          update((a) => {
            if (!a.identity) return;
            a.identity.nameservers = v;
            if (v === Nameservers.OWN && a.identity.nameserverNames.length === 0) {
              a.identity.nameserverNames = suggestNameservers(a.identity.hostname);
              setNames(a.identity.nameserverNames.join(", "));
            }
          });
        }}
      />
      {id.nameservers === Nameservers.OWN && (
        <Field
          label="Name servers"
          value={names}
          onChange={(e) => {
            setNames(e.target.value);
            const list = e.target.value
              .split(",")
              .map((n) => n.trim())
              .filter(Boolean);
            update((a) => {
              if (a.identity) a.identity.nameserverNames = list;
            });
          }}
          hint="At least two names, separated by commas, such as ns1.example.com, ns2.example.com. Let both lead to this server, with an A record for each."
          autoComplete="off"
        />
      )}
    </>
  );
}

/** Whom the authority for certificates may write to. */
export function ContactField({ answers, update }: FieldsProps) {
  const id = answers.identity;
  if (!id) return null;
  return (
    <Field
      label="Contact email for certificates"
      type="email"
      value={id.acmeEmail}
      onChange={(e) =>
        update((a) => {
          if (a.identity) a.identity.acmeEmail = e.target.value;
        })
      }
      hint="Optional. Let's Encrypt no longer writes about certificates that expire: Innkeeper tells you."
    />
  );
}

/** Through whom the installation sends its own emails. */
export function RelayFields({ answers, update, setup, secrets, setSecrets }: FieldsProps) {
  const e = answers.email;
  if (!e) return null;
  return (
    <>
      <div className="grid gap-4 sm:grid-cols-[2fr_1fr]">
        <Field
          label="Relay"
          value={e.host}
          onChange={(ev) =>
            update((a) => {
              if (a.email) a.email.host = ev.target.value;
            })
          }
          hint="Its host name, such as smtp.example.com. Leave it empty for none."
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label="Port"
          type="number"
          min={1}
          max={65535}
          placeholder={String(relayPort)}
          value={e.port || ""}
          onChange={(ev) =>
            update((a) => {
              if (a.email) a.email.port = Number(ev.target.value) || 0;
            })
          }
          hint="587, or 465 for TLS from the start."
        />
      </div>
      <Field
        label="Emails are from"
        type="email"
        value={e.sender}
        onChange={(ev) =>
          update((a) => {
            if (a.email) a.email.sender = ev.target.value;
          })
        }
        hint="An address that the relay lets you write from."
        autoComplete="off"
      />
      <Field
        label="User name"
        value={e.user}
        onChange={(ev) =>
          update((a) => {
            if (a.email) a.email.user = ev.target.value;
          })
        }
        hint="Often the address itself. Leave it empty if the relay asks for no password."
        autoComplete="off"
        spellCheck={false}
      />
      {e.user.trim() !== "" && (
        <Field
          label="Password"
          type="password"
          autoComplete="off"
          value={secrets.smtpPassword ?? ""}
          onChange={(ev) => setSecrets({ ...secrets, smtpPassword: ev.target.value || undefined })}
          hint={
            setup.secrets?.smtpPassword
              ? "One is stored, for this relay and user name. It is never shown; type a new one to replace it."
              : "Many providers want one made for this, an app password. Stored encrypted; it is never shown again."
          }
        />
      )}
    </>
  );
}

/** Whether what the projects send takes the same way. It needs a relay. */
export function ProjectMailFields({ answers, update }: FieldsProps) {
  const e = answers.email;
  if (!e) return null;
  return (
    <>
      {
        <Checkbox
          label="The projects' mail goes through it, too"
          hint="For servers whose hoster closes port 25, or whose address has a bad name. The relay must let you send for all domains with mailboxes here."
          checked={e.projects}
          onChange={(ev) =>
            update((a) => {
              if (a.email) a.email.projects = ev.target.checked;
            })
          }
        />
      }
      {e.projects && (
        <Field
          label="What SPF needs"
          value={e.spf}
          onChange={(ev) =>
            update((a) => {
              if (a.email) a.email.spf = ev.target.value;
            })
          }
          hint="What the relay's provider asks for in a domain's SPF record, such as include:relay.example.com. Innkeeper adds it to the record of every domain. Leave it empty if there is nothing."
          autoComplete="off"
          spellCheck={false}
        />
      )}
    </>
  );
}

/** The service outside that hears when this server is off. */
export function WatchdogField({ answers, update }: FieldsProps) {
  return (
    <Field
      label="Watchdog"
      type="url"
      value={answers.watchdogUrl}
      onChange={(ev) =>
        update((a) => {
          a.watchdogUrl = ev.target.value;
        })
      }
      hint="Innkeeper cannot write when its own server is off. A service outside can: it gives you an address, Innkeeper calls it every minute, and when the calls stop, the service tells you. Healthchecks.io is one. Leave it empty for none."
      autoComplete="off"
      spellCheck={false}
    />
  );
}

/** Where backups go: the places, and what to say of the one that is chosen. */
export function PlaceFields(props: FieldsProps) {
  return (
    <>
      <PlaceChoice {...props} />
      <PlaceDetails {...props} />
    </>
  );
}

/** The places that backups can go to. A page that asks for nothing else has large ones, and its own title. */
export function PlaceChoice({ answers, update, large = false }: FieldsProps & { large?: boolean }) {
  return (
    <ChoiceGroup
      legend="Backups go to"
      hideLegend={large}
      name="target"
      layout={large ? "large" : "stack"}
      choices={backupTargets}
      value={answers.backups?.target ?? BackupTarget.UNSPECIFIED}
      onChange={(v) =>
        update((a) => {
          if (!a.backups) return;
          a.backups.target = v;
          if (v === BackupTarget.LOCAL) a.backups.localPath ||= "/var/backups/innkeeper";
        })
      }
    />
  );
}

/** Where that place is, and the key to it. */
export function PlaceDetails({ answers, update, setup, secrets, setSecrets }: FieldsProps) {
  const b = answers.backups;
  if (!b) return null;
  return (
    <>
      {b.target === BackupTarget.NONE && (
        <Notice tone="warning">
          Without backups, a failed disk or a mistake can lose every site for good.
        </Notice>
      )}
      {b.target === BackupTarget.LOCAL && (
        <Field
          label="Directory"
          value={b.localPath}
          onChange={(e) =>
            update((a) => {
              if (a.backups) a.backups.localPath = e.target.value;
            })
          }
          hint="An absolute path, ideally on another disk. On the same disk as the projects, backups do not survive the loss of the server."
          autoComplete="off"
        />
      )}
      {b.target === BackupTarget.S3 && b.s3 && (
        <>
          <Field
            label="Endpoint"
            type="url"
            value={b.s3.endpoint}
            onChange={(e) =>
              update((a) => {
                if (a.backups?.s3) a.backups.s3.endpoint = e.target.value;
              })
            }
            hint="An https URL, such as https://s3.eu-central-1.amazonaws.com."
          />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              label="Bucket"
              value={b.s3.bucket}
              onChange={(e) =>
                update((a) => {
                  if (a.backups?.s3) a.backups.s3.bucket = e.target.value;
                })
              }
              autoComplete="off"
            />
            <Field
              label="Region"
              value={b.s3.region}
              onChange={(e) =>
                update((a) => {
                  if (a.backups?.s3) a.backups.s3.region = e.target.value;
                })
              }
              hint="If the provider needs one."
              autoComplete="off"
            />
          </div>
          <Field
            label="Access key ID"
            value={b.s3.accessKeyId}
            onChange={(e) =>
              update((a) => {
                if (a.backups?.s3) a.backups.s3.accessKeyId = e.target.value;
              })
            }
            autoComplete="off"
          />
          <SecretField
            label="Secret key"
            stored={Boolean(setup.secrets?.s3SecretKey)}
            value={secrets.s3SecretKey}
            onChange={(v) => setSecrets({ ...secrets, s3SecretKey: v })}
          />
        </>
      )}
    </>
  );
}

/** How long backups stay. */
export function KeepFields({ answers, update }: FieldsProps) {
  const b = answers.backups;
  if (!b?.keep) return null;
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">How long backups are kept</legend>
      <div className="grid gap-4 sm:grid-cols-3">
        <KeepField
          label="Every backup, days"
          min={1}
          max={366}
          value={b.keep.days}
          onChange={(n) =>
            update((a) => {
              if (a.backups?.keep) a.backups.keep.days = n;
            })
          }
        />
        <KeepField
          label="Then one a week, weeks"
          min={0}
          max={260}
          value={b.keep.weeks}
          onChange={(n) =>
            update((a) => {
              if (a.backups?.keep) a.backups.keep.weeks = n;
            })
          }
        />
        <KeepField
          label="Then one a month, months"
          min={0}
          max={120}
          value={b.keep.months}
          onChange={(n) =>
            update((a) => {
              if (a.backups?.keep) a.backups.keep.months = n;
            })
          }
        />
      </div>
      <p className="text-xs text-fg-muted">
        What does not change is stored once, so older backups cost little.
      </p>
    </fieldset>
  );
}

function KeepField({
  label,
  min,
  max,
  value,
  onChange,
}: {
  label: string;
  min: number;
  max: number;
  value: number;
  onChange: (n: number) => void;
}) {
  return (
    <Field
      label={label}
      type="number"
      required
      min={min}
      max={max}
      value={value}
      onChange={(e) => onChange(Math.max(0, Math.trunc(Number(e.target.value))))}
    />
  );
}

/** Whose language model is asked. */
export function AiFields({ answers, update, setup, secrets, setSecrets }: FieldsProps) {
  const ai = answers.ai;
  if (!ai) return null;
  const compatible = ai.provider === AiProvider.OPENAI_COMPATIBLE;
  // A key goes to the provider that it was entered for, and is forgotten with it.
  const before = setup.answers?.ai;
  const stored =
    Boolean(setup.secrets?.aiKey) &&
    before?.provider === ai.provider &&
    (!compatible || before.baseUrl === ai.baseUrl);
  return (
    <>
      <SelectField
        label="AI provider"
        value={ai.provider}
        onChange={(e) =>
          update((a) => {
            if (a.ai) a.ai.provider = Number(e.target.value);
          })
        }
      >
        <option value={0} disabled>
          Choose…
        </option>
        {aiProviders.map((p) => (
          <option key={p.value} value={p.value}>
            {p.label}
          </option>
        ))}
      </SelectField>
      {compatible && (
        <Field
          label="Base URL"
          type="url"
          value={ai.baseUrl}
          onChange={(e) =>
            update((a) => {
              if (a.ai) a.ai.baseUrl = e.target.value;
            })
          }
          hint="Such as http://localhost:11434/v1 for Ollama."
        />
      )}
      {(needsKey(ai.provider) || compatible || stored) && (
        <SecretField
          label="API key"
          stored={stored}
          value={secrets.aiKey}
          onChange={(v) => setSecrets({ ...secrets, aiKey: v })}
          hint={compatible ? "If the endpoint needs one." : undefined}
        />
      )}
    </>
  );
}

function SecretField({
  label,
  stored,
  value,
  onChange,
  hint,
}: {
  label: string;
  stored: boolean;
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  hint?: string;
}) {
  const removing = value === "" && stored;
  return (
    <div className="flex flex-col gap-2">
      <Field
        label={label}
        type="password"
        autoComplete="off"
        value={value ?? ""}
        onChange={(e) => onChange(e.target.value === "" ? undefined : e.target.value)}
        hint={
          stored
            ? "A key is stored. It is never shown; type a new one to replace it."
            : (hint ?? "Stored encrypted. It is never shown again.")
        }
      />
      {stored && (
        <div className="flex items-center gap-3">
          <Button
            variant="secondary"
            onClick={() => onChange(removing ? undefined : "")}
            aria-pressed={removing}
          >
            {removing ? "Keep the stored key" : "Remove the stored key"}
          </Button>
          {removing && <span className="text-sm text-fg-muted">It is removed when you save.</span>}
        </div>
      )}
    </div>
  );
}
