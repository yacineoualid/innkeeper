// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  BackupTarget,
  type Check,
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
  describeCheck,
  isControl,
  models,
  panelAddress,
  profileName,
  profileOf,
  purposes,
  taxRegimes,
} from "../../lib/setup.ts";
import {
  AddressFields,
  AiFields,
  ContactField,
  DnsFields,
  type FieldsProps,
  KeepFields,
  PlaceFields,
  ProjectMailFields,
  RelayFields,
  type SecretsDraft,
  WatchdogField,
} from "./Fields.tsx";

export type { SecretsDraft };

/** What every step gets: the answers being edited and the wizard's state. */
export type StepProps = FieldsProps;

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
        move roles to other servers later.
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

function IdentityStep(props: StepProps) {
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        How the installation names itself. The fields start with what this server detected.
      </Intro>
      <PanelAddress host={props.answers.identity?.panelDomain ?? ""} />
      <AddressFields {...props} />
      <DnsFields {...props} />
      <ContactField {...props} />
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

function EmailStep(props: StepProps) {
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Innkeeper writes to owners and system administrators when something is wrong, such as a
        failed backup, a full disk or a site that is down, through the SMTP relay of your email
        provider or of a sending service. Without a relay, only the console shows it. The connection
        is always encrypted.
      </Intro>
      <RelayFields {...props} />
      {props.answers.email?.host.trim() && <ProjectMailFields {...props} />}
      <WatchdogField {...props} />
      {!props.setup.finishedAt && (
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

function BackupsStep(props: StepProps) {
  const target = props.answers.backups?.target;
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Every project is backed up each night, encrypted, to the place you choose here. When you
        save it, the server tries it with a small file.
      </Intro>
      <PlaceFields {...props} />
      {(target === BackupTarget.LOCAL || target === BackupTarget.S3) && <KeepFields {...props} />}
    </div>
  );
}

function BusinessStep({ answers, update, setup }: StepProps) {
  const biz = answers.business;
  if (!biz) return null;
  const set = (change: (b: NonNullable<SetupAnswers["business"]>) => void) =>
    update((a) => a.business && change(a.business));
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Who sells, as your invoices will name them. You can change it later, under Seller and taxes.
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
        {/* After setup, the page Brands has it, with the logo. */}
        {!setup.finishedAt && (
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
        )}
      </div>
    </div>
  );
}

function AiStep(props: StepProps) {
  return (
    <div className="flex flex-col gap-4">
      <Intro>
        Optional. With a provider's key, or a model on a machine of your own, you can ask what is
        wrong on your servers. It can look, and change nothing. Nothing is sent before somebody
        asks. You choose the model and a budget in Settings, after setup.
      </Intro>
      <AiFields {...props} />
    </div>
  );
}
