// SPDX-License-Identifier: AGPL-3.0-only

import { BackupTarget, HostingModel, Purpose, type SetupAnswers } from "@innkeeper/api";
import { Checkbox, ChoiceGroup, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { Building2, House, ShoppingCart } from "lucide-react";
import type { ReactNode } from "react";
import { describeRetention } from "../../lib/backups.ts";
import { nodeRoles } from "../../lib/nodes.ts";
import {
  hasPlace,
  isControl,
  panelAddress,
  purposeOf,
  type Question,
  setUse,
  taxRegimes,
  type Use,
} from "../../lib/setup.ts";
import { EmailChecks } from "./EmailChecks.tsx";
import {
  AddressFields,
  ContactField,
  DnsFields,
  type FieldsProps,
  KeepFields,
  PlaceChoice,
  PlaceDetails,
  ProjectMailFields,
  RelayFields,
  WatchdogField,
} from "./Fields.tsx";

/** What belongs to a question: choices, and fields in a card below them. */
export function QuestionFields({ question, ...props }: { question: Question } & FieldsProps) {
  switch (question) {
    case "for":
      return <WhatFor {...props} />;
    case "servers":
      return <HowMany {...props} />;
    case "called":
      return <Called {...props} />;
    case "emails":
      return <Emails {...props} />;
    case "backups":
      return <Backups {...props} />;
    case "sells":
      return (
        <Fields>
          <SellerFields {...props} />
        </Fields>
      );
  }
}

/** Whether nothing more has to be chosen before one goes on. What is typed, the server checks. */
export function isChosen(q: Question, a: SetupAnswers): boolean {
  if (q === "for") return a.purpose !== Purpose.UNSPECIFIED;
  if (q === "servers") return a.hostingModel !== HostingModel.UNSPECIFIED;
  return q !== "backups" || hasPlace(a) || a.backups?.target === BackupTarget.NONE;
}

function Fields({ children }: { children: ReactNode }) {
  return (
    <div className="flex flex-col gap-4 rounded-2xl border border-line bg-surface p-5">
      {children}
    </div>
  );
}

/** What hardly anybody has to look at on the first day. */
function More({ what, children }: { what: string; children: ReactNode }) {
  return (
    <details className="group border-t border-line pt-4">
      <summary className="cursor-pointer font-medium">{what}</summary>
      <div className="flex flex-col gap-4 pt-4">{children}</div>
    </details>
  );
}

const uses: { value: Use; label: string; hint: string; icon: ReactNode }[] = [
  {
    value: "own",
    label: "My own sites and apps",
    hint: "One place for what you run yourself. No customers, no bills.",
    icon: <House size={22} />,
  },
  {
    value: "clients",
    label: "The sites of my clients",
    hint: "They can sign in, and ask for help. You bill them somewhere else.",
    icon: <Building2 size={22} />,
  },
  {
    value: "business",
    label: "A hosting business",
    hint: "People order for themselves, pay, and ask for help.",
    icon: <ShoppingCart size={22} />,
  },
];

function WhatFor({ answers, update }: FieldsProps) {
  return (
    <ChoiceGroup<Use | "">
      legend="What is this server for?"
      hideLegend
      name="use"
      layout="large"
      choices={uses}
      value={purposeOf(answers) ?? ""}
      onChange={(use) => use && update((a) => setUse(a, use))}
    />
  );
}

function HowMany({ answers, update }: FieldsProps) {
  return (
    <ChoiceGroup
      legend="How many servers will there be?"
      hideLegend
      name="servers"
      layout="large"
      choices={[
        {
          value: HostingModel.SINGLE,
          label: "Only this one",
          hint: "It has the sites, their mail and their databases.",
        },
        {
          value: HostingModel.SHARED,
          label: "Several, in time",
          hint: "More room for sites on others, or name servers in two places.",
        },
      ]}
      value={answers.hostingModel}
      onChange={(v) =>
        update((a) => {
          a.hostingModel = v;
        })
      }
    />
  );
}

function Called(props: FieldsProps) {
  const { answers, update, setup } = props;
  return (
    <div className="flex flex-col gap-4">
      <PanelAddress host={answers.identity?.panelDomain ?? ""} />
      <Fields>
        <AddressFields {...props} />
        <DnsFields {...props} />
        <More what="What this server does, and whom to write to about certificates">
          {!setup.localServer && (
            <Notice tone="warning">
              This server's agent has not joined yet, so these roles will not be set at the end. The
              installer joins it; you can also add it on the Servers page.
            </Notice>
          )}
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-sm font-medium">
              What {setup.localServer?.name || "this server"} does
            </legend>
            <p className="text-xs text-fg-muted">
              With only one server, it is all of it. This cannot be changed once the setup is done.
            </p>
            {nodeRoles.map((r) => (
              <Checkbox
                key={r.role}
                label={r.name}
                hint={isControl(r.role) ? "Always on this server." : r.description}
                checked={isControl(r.role) || answers.roles.includes(r.role)}
                disabled={isControl(r.role)}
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
          <ContactField {...props} />
        </More>
      </Fields>
    </div>
  );
}

/** Where the panel is, which the installer decides, and how to change it. */
function PanelAddress({ host }: { host: string }) {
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

function Emails(props: FieldsProps) {
  return (
    <Fields>
      <RelayFields {...props} />
      <More what="When this server is off, and mail from the server itself">
        <WatchdogField {...props} />
        {props.answers.email?.host.trim() && <ProjectMailFields {...props} />}
        <section aria-label="Email health" className="flex flex-col gap-3">
          <h2 className="font-medium">Mail from this server itself</h2>
          <p className="text-sm text-fg-muted">
            It reaches inboxes only if the server can open port 25 to other mail servers and its
            addresses have reverse DNS that points back. The checks take up to 20 seconds. They are
            advice: nothing here blocks setup.
          </p>
          <EmailChecks />
        </section>
      </More>
    </Fields>
  );
}

function Backups(props: FieldsProps) {
  return (
    <div className="flex flex-col gap-6">
      <PlaceChoice {...props} large />
      {hasPlace(props.answers) && (
        <Fields>
          <PlaceDetails {...props} />
          <More what={`Kept: ${lower(describeRetention(props.answers.backups?.keep))}`}>
            <KeepFields {...props} />
          </More>
        </Fields>
      )}
    </div>
  );
}

const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

/** Who sells, as far as the first bill needs it. All else is under Seller and taxes. */
function SellerFields({ answers, update }: FieldsProps) {
  const biz = answers.business;
  if (!biz) return null;
  const set = (change: (b: NonNullable<SetupAnswers["business"]>) => void) =>
    update((a) => a.business && change(a.business));
  return (
    <>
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
      <More what="The numbers of bills, and your shop">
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
      </More>
    </>
  );
}
