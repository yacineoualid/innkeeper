// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  AiProvider,
  BackupTarget,
  type Check,
  Nameservers,
  type Setup,
  type SetupAnswers,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Checkbox,
  ChoiceGroup,
  Field,
  Notice,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { nodeRoles } from "../../lib/nodes.ts";
import {
  aiProviders,
  backupTargets,
  describeCheck,
  isControl,
  models,
  nameserverChoices,
  needsKey,
  panelAddress,
  profileName,
  profileOf,
  purposes,
  relayPort,
  suggestNameservers,
  taxRegimes,
} from "../../lib/setup.ts";

/** Secrets typed in the wizard; a field left undefined keeps the stored one. */
export interface SecretsDraft {
  s3SecretKey?: string;
  aiKey?: string;
  smtpPassword?: string;
}

/** What every step gets: the answers being edited and the wizard's state. */
export interface StepProps {
  answers: SetupAnswers;
  update: (change: (a: SetupAnswers) => void) => void;
  setup: Setup;
  secrets: SecretsDraft;
  setSecrets: (s: SecretsDraft) => void;
}

/** The form of one step. */
export function StepFields({ step, ...props }: { step: SetupStep } & StepProps) {
  switch (step) {
    case SetupStep.PURPOSE:
      return <PurposeStep {...props} />;
    case SetupStep.HOSTING_MODEL:
      return <ModelStep {...props} />;
    case SetupStep.ROLES:
      return <RolesStep {...props} />;
    case SetupStep.IDENTITY:
      return <IdentityStep {...props} />;
    case SetupStep.EMAIL:
      return <EmailStep {...props} />;
    case SetupStep.BACKUPS:
      return <BackupsStep {...props} />;
    case SetupStep.BUSINESS:
      return <BusinessStep {...props} />;
    case SetupStep.AI:
      return <AiStep {...props} />;
    default:
      return null;
  }
}

function Intro({ children }: { children: ReactNode }) {
  return <p className="text-sm text-fg-muted">{children}</p>;
}

function Fixed({ setup }: { setup: Setup }) {
  if (!setup.finishedAt) return null;
  return (
    <Notice tone="info">
      Setup is finished, so this answer is fixed. Changing the profile later will be a guided
      migration.
    </Notice>
  );
}

function PurposeStep({ answers, update, setup }: StepProps) {
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        This decides which sections the console shows. A commercial service adds customers, billing
        and support; your own apps and sites keep things simple.
      </Intro>
      <Fixed setup={setup} />
      <ChoiceGroup
        legend="What are you installing Innkeeper for?"
        name="purpose"
        choices={purposes}
        value={answers.purpose}
        onChange={(v) =>
          !setup.finishedAt &&
          update((a) => {
            a.purpose = v;
          })
        }
      />
    </div>
  );
}

function ModelStep({ answers, update, setup }: StepProps) {
  const profile = profileOf(answers.purpose, answers.hostingModel);
  return (
    <div className="flex flex-col gap-4">
      <Intro>Shared hosting isolates each account and can spread over many servers.</Intro>
      <Fixed setup={setup} />
      <ChoiceGroup
        legend="How will you host?"
        name="model"
        choices={models}
        value={answers.hostingModel}
        onChange={(v) =>
          !setup.finishedAt &&
          update((a) => {
            a.hostingModel = v;
          })
        }
      />
      {profile !== 0 && (
        <p className="text-sm">
          Profile: <strong>{profileName(profile)}</strong>
        </p>
      )}
    </div>
  );
}

function RolesStep({ answers, update, setup }: StepProps) {
  const local = setup.localServer;
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        A role is a job this server does. One server can do them all; with shared hosting you can
        move roles to other servers later. Mail and DNS do nothing yet: they come in later versions.
      </Intro>
      {local ? (
        <p className="text-sm">
          This server is <strong>{local.name}</strong>
          {local.online ? ", online." : ", not connected right now."}
        </p>
      ) : (
        <Notice tone="warning">
          This server's agent has not joined yet, so these roles will not be set when you finish.
          The installer joins it; you can also add it on the Servers page.
        </Notice>
      )}
      <Fixed setup={setup} />
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1 text-sm font-medium">Roles of this server</legend>
        {nodeRoles.map((r) => (
          <Checkbox
            key={r.role}
            label={r.name}
            hint={isControl(r.role) ? "Always on this server." : r.description}
            checked={isControl(r.role) || answers.roles.includes(r.role)}
            disabled={isControl(r.role) || Boolean(setup.finishedAt)}
            onChange={(e) =>
              update((a) => {
                a.roles = e.target.checked
                  ? [...a.roles, r.role]
                  : a.roles.filter((role) => role !== r.role);
              })
            }
          />
        ))}
      </fieldset>
    </div>
  );
}

function IdentityStep({ answers, update, setup }: StepProps) {
  const id = answers.identity;
  const [names, setNames] = useState(id?.nameserverNames.join(", ") ?? "");
  if (!id) return null;
  const detected = setup.detected;
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        How the installation names itself. The fields start with what this server detected.
      </Intro>
      <PanelAddress host={id.panelDomain} />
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
    </div>
  );
}

/** Where the panel is, which the installer decides, and how to change it. */
export function PanelAddress({ host }: { host: string }) {
  const kind = panelAddress(host);
  const change = (
    <code className="mt-2 block w-fit max-w-full overflow-x-auto rounded bg-page px-2 py-1 font-mono text-xs">
      sudo bash install.sh --domain panel.example.com
    </code>
  );
  if (kind === "own") {
    return (
      <p className="text-sm">
        The panel is at <strong className="break-all">{host}</strong>. Passkeys belong to that
        address; only the installer changes it.
      </p>
    );
  }
  return (
    <Notice tone="info">
      {kind === "free" ? (
        <>
          The panel is at <strong className="break-all">{host}</strong>, a name of the free service
          sslip.io, which Innkeeper does not run. If you have a domain, give the panel a name of
          your own, best now: everybody needs a new passkey at a new address. Add a DNS record that
          leads to this server, then run the installer again there:
        </>
      ) : (
        <>
          The panel has no address: you reach it through an SSH tunnel. Passkeys made here do not
          work at an address later. To give it one, best now, run the installer again on the server:
        </>
      )}
      {change}
    </Notice>
  );
}

/** Runs the email health checks and shows their results. */
export function EmailChecks() {
  const transport = useTransport();
  const [checks, setChecks] = useState<Check[]>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function run() {
    setBusy(true);
    setError(undefined);
    try {
      const res = await createClient(SetupService, transport).checkEmail({});
      setChecks(res.checks);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <div>
        <Button busy={busy} onClick={run}>
          {checks ? "Check again" : "Run the checks"}
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {checks && (
        <ul className="flex flex-col gap-3" aria-label="Email health checks">
          {checks.map((c) => {
            const d = describeCheck(c.result);
            return (
              <li key={c.id} className="flex flex-col gap-1 rounded-md border border-line p-3">
                <div className="flex items-start gap-2">
                  <Badge tone={d.tone}>{d.label}</Badge>
                  <p className="text-sm">{c.message}</p>
                </div>
                {c.fix && <p className="text-sm text-fg-muted">{c.fix}</p>}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

function EmailStep({ answers, update, setup, secrets, setSecrets }: StepProps) {
  const e = answers.email;
  if (!e) return null;
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Innkeeper writes to owners and system administrators when something is wrong, such as a
        failed backup, a full disk or a site that is down, through the SMTP relay of your email
        provider or of a sending service. Without a relay, only the console shows it. The connection
        is always encrypted.
      </Intro>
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
      {e.host.trim() !== "" && (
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
      )}
      {e.host.trim() !== "" && e.projects && (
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
      {!setup.finishedAt && (
        <section
          aria-label="Email health"
          className="flex flex-col gap-3 border-t border-line pt-4"
        >
          <h3 className="font-medium">Mail from this server itself</h3>
          <Intro>
            It reaches inboxes only if the server can open port 25 to other mail servers and its
            addresses have reverse DNS that points back. The checks take up to 20 seconds. They are
            advice: nothing here blocks setup.
          </Intro>
          <EmailChecks />
        </section>
      )}
    </div>
  );
}

/** How the last emails went, and a button that sends one, for Settings. */
export function EmailRelayStatus({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [sentTo, setSentTo] = useState<string>();
  const [error, setError] = useState<string>();
  const status = setup.emailStatus;

  if (!setup.answers?.email?.host) {
    return (
      <Notice tone="warning">
        Nobody is written to when something is wrong. Add a relay to change that.
      </Notice>
    );
  }

  async function send() {
    setBusy(true);
    setError(undefined);
    setSentTo(undefined);
    try {
      const res = await createClient(SetupService, transport).sendTestEmail({});
      setSentTo(res.address);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
      void queryClient.invalidateQueries();
    }
  }

  return (
    <>
      {status?.problem && !error && (
        <Notice tone="danger">
          An email could not be sent{status.failedAt && ` (${formatTime(status.failedAt)})`}.{" "}
          {status.problem}
        </Notice>
      )}
      {status?.sentAt && (
        <p className="text-sm text-fg-muted">
          The relay last took an email {formatTime(status.sentAt)}.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {sentTo && (
        <Notice tone="info">
          The relay took an email to {sentTo}. If it does not arrive, look among the junk mail, and
          check that the relay may send for the sender's domain.
        </Notice>
      )}
      {canManage && (
        <div>
          <Button busy={busy} onClick={send}>
            Send a test email
          </Button>
        </div>
      )}
    </>
  );
}

/** What came of the last calls of the watchdog outside, for Settings. */
export function WatchdogState({ setup }: { setup: Setup }) {
  const status = setup.watchdogStatus;
  if (!setup.answers?.watchdogUrl || !status) return null;
  if (status.problem) {
    return (
      <Notice tone="danger">
        The watchdog could not be called: {status.problem}.
        {status.calledAt && ` It last answered ${formatTime(status.calledAt)}.`}
      </Notice>
    );
  }
  return (
    <p className="text-sm text-fg-muted">
      {status.calledAt
        ? `The watchdog last answered ${formatTime(status.calledAt)}.`
        : "The watchdog is called within a minute."}
    </p>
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

function BackupsStep({ answers, update, setup, secrets, setSecrets }: StepProps) {
  const b = answers.backups;
  if (!b) return null;
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Every project is backed up each night, encrypted, to the place you choose here. When you
        save it, the server tries it with a small file.
      </Intro>
      <ChoiceGroup
        legend="Backups go to"
        name="target"
        choices={backupTargets}
        value={b.target}
        onChange={(v) =>
          update((a) => {
            if (a.backups) a.backups.target = v;
          })
        }
      />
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
          hint="An absolute path, ideally on another disk, such as /var/backups/innkeeper. On the same disk as the projects, backups do not survive the loss of the server."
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
      {b.target === BackupTarget.REMOTE && b.remote && (
        <>
          <div className="grid gap-4 sm:grid-cols-[1fr_8rem]">
            <Field
              label="Server"
              value={b.remote.host}
              onChange={(e) =>
                update((a) => {
                  if (a.backups?.remote) a.backups.remote.host = e.target.value;
                })
              }
              hint="A host name or an IP address."
              autoComplete="off"
            />
            <Field
              label="Port"
              type="number"
              min={1}
              max={65535}
              value={b.remote.port || ""}
              placeholder="22"
              onChange={(e) =>
                update((a) => {
                  if (a.backups?.remote) a.backups.remote.port = Number(e.target.value);
                })
              }
            />
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              label="User"
              value={b.remote.user}
              onChange={(e) =>
                update((a) => {
                  if (a.backups?.remote) a.backups.remote.user = e.target.value;
                })
              }
              autoComplete="off"
            />
            <Field
              label="Directory there"
              value={b.remote.path}
              onChange={(e) =>
                update((a) => {
                  if (a.backups?.remote) a.backups.remote.path = e.target.value;
                })
              }
              autoComplete="off"
            />
          </div>
        </>
      )}
      {b.target === BackupTarget.REMOTE && (
        <Notice tone="warning">
          Backups over SSH come in a later version. Until then, nothing is backed up. Choose a
          directory or a bucket to have backups now.
        </Notice>
      )}
      {(b.target === BackupTarget.LOCAL || b.target === BackupTarget.S3) && b.keep && (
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
      )}
    </div>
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

function BusinessStep({ answers, update }: StepProps) {
  const biz = answers.business;
  if (!biz) return null;
  const set = (change: (b: NonNullable<SetupAnswers["business"]>) => void) =>
    update((a) => a.business && change(a.business));
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Invoices and the storefront use these details in a later version. Payment gateways and plans
        are set up then.
      </Intro>
      <Field
        label="Legal name"
        value={biz.legalName}
        onChange={(e) =>
          set((b) => {
            b.legalName = e.target.value;
          })
        }
        autoComplete="organization"
      />
      <TextArea
        label="Address"
        rows={3}
        value={biz.address}
        onChange={(e) =>
          set((b) => {
            b.address = e.target.value;
          })
        }
        autoComplete="street-address"
      />
      <div className="grid gap-4 sm:grid-cols-3">
        <Field
          label="Country"
          value={biz.country}
          maxLength={2}
          onChange={(e) =>
            set((b) => {
              b.country = e.target.value.toUpperCase();
            })
          }
          hint="Two letters, such as FR."
          autoComplete="country"
        />
        <Field
          label="Currency"
          value={biz.currency}
          maxLength={3}
          onChange={(e) =>
            set((b) => {
              b.currency = e.target.value.toUpperCase();
            })
          }
          hint="Three letters, such as EUR."
        />
        <Field
          label="Tax number"
          value={biz.taxId}
          onChange={(e) =>
            set((b) => {
              b.taxId = e.target.value;
            })
          }
          hint="If you have one."
        />
      </div>
      <SelectField
        label="Tax regime"
        value={biz.taxRegime}
        onChange={(e) =>
          set((b) => {
            b.taxRegime = Number(e.target.value);
          })
        }
      >
        <option value={0} disabled>
          Choose…
        </option>
        {taxRegimes.map((t) => (
          <option key={t.value} value={t.value}>
            {t.label}
          </option>
        ))}
      </SelectField>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field
          label="Invoice prefix"
          value={biz.invoicePrefix}
          onChange={(e) =>
            set((b) => {
              b.invoicePrefix = e.target.value;
            })
          }
        />
        <Field
          label="Next invoice number"
          type="number"
          min={1}
          value={biz.invoiceNextNumber.toString()}
          onChange={(e) =>
            set((b) => {
              b.invoiceNextNumber = BigInt(e.target.value || "1");
            })
          }
        />
      </div>
      <div className="grid gap-4 sm:grid-cols-[1fr_8rem]">
        <Field
          label="Storefront domain"
          value={biz.storefrontDomain}
          onChange={(e) =>
            set((b) => {
              b.storefrontDomain = e.target.value;
            })
          }
          hint="Where customers order, such as example.com. Optional."
          autoComplete="off"
        />
        <Field
          label="Brand colour"
          type="color"
          value={biz.brandColor || "#000000"}
          onChange={(e) =>
            set((b) => {
              b.brandColor = e.target.value;
            })
          }
        />
      </div>
    </div>
  );
}

function AiStep({ answers, update, setup, secrets, setSecrets }: StepProps) {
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
    <div className="flex flex-col gap-4">
      <Intro>
        Optional. With a provider's key, or a model on a machine of your own, you can ask what is
        wrong on your servers. It can look, and change nothing. Nothing is sent before somebody
        asks. You choose the model and a budget in Settings, after setup.
      </Intro>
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
    </div>
  );
}
