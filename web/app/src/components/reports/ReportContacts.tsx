// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type ReadReportContactsResponse, ReportService } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { CopyField } from "../panel/CopyField.tsx";

/** Where authorities, customers and owners of copyrights in the USA reach the host. */
export function ReportContacts({ canChange }: { canChange: boolean }) {
  const { data, error, refetch } = useQuery(ReportService.method.readReportContacts);
  return (
    <Card
      title="Where others reach you"
      description="The page for reports shows this. In the EU, every host has to have an address for the authorities, with the languages that can be used, and one for customers that a person reads."
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && (
        <div className="flex flex-col gap-5">
          <CopyField label="Address of the page" caption="The page" value={data.url} />
          {canChange ? (
            <ContactsForm data={data} onSaved={refetch} />
          ) : (
            <p className="text-sm text-fg-muted">
              Whoever may change the settings can change it here.
            </p>
          )}
        </div>
      )}
    </Card>
  );
}

function ContactsForm({
  data,
  onSaved,
}: {
  data: ReadReportContactsResponse;
  onSaved: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const c = data.contacts;
  const agent = c?.copyrightAgent;
  const [customers, setCustomers] = useState(c?.customersEmail ?? "");
  const [authorities, setAuthorities] = useState(c?.authoritiesEmail ?? "");
  const [languages, setLanguages] = useState(c?.authoritiesLanguages.join(", ") ?? "");
  const [usa, setUsa] = useState(!!agent);
  const [name, setName] = useState(agent?.name ?? "");
  const [address, setAddress] = useState(agent?.address.join("\n") ?? "");
  const [phone, setPhone] = useState(agent?.phone ?? "");
  const [email, setEmail] = useState(agent?.email ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [saved, setSaved] = useState(false);

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setSaved(false);
    try {
      await createClient(ReportService, transport).saveReportContacts({
        contacts: {
          customersEmail: customers,
          authoritiesEmail: authorities,
          authoritiesLanguages: languages.split(/[\s,;]+/).filter(Boolean),
          copyrightAgent: usa ? { name, address: address.split("\n"), phone, email } : undefined,
        },
      });
      setSaved(true);
      await onSaved();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const instead = (what?: string) => (what ? ` Without one, it is ${what}.` : "");
  return (
    <form
      aria-label="Where others reach you"
      noValidate
      onSubmit={save}
      className="flex flex-col gap-4"
    >
      <Field
        label="Email address for customers"
        type="email"
        hint={`Also for whoever thinks that a decision is wrong. A person has to read it.${instead(c?.customersEmail ? undefined : data.shown?.customersEmail)}`}
        value={customers}
        onChange={(e) => setCustomers(e.target.value)}
      />
      <Field
        label="Email address for the authorities"
        type="email"
        hint={`Without one, it is the one for customers.`}
        value={authorities}
        onChange={(e) => setAuthorities(e.target.value)}
      />
      <Field
        label="Languages for the authorities"
        hint="With two letters each, such as de, en. English should be among them, and a language of your country."
        placeholder={data.shown?.authoritiesLanguages.join(", ")}
        value={languages}
        onChange={(e) => setLanguages(e.target.value)}
      />
      <Checkbox
        label="We have named an agent to the Copyright Office of the USA"
        hint="Then you are not liable there for what customers copy, if you act on reports. It has to be renewed every three years."
        checked={usa}
        onChange={(e) => setUsa(e.target.checked)}
      />
      {usa && (
        <>
          <Field label="The agent’s name" value={name} onChange={(e) => setName(e.target.value)} />
          <TextArea
            label="The agent’s address"
            rows={3}
            value={address}
            onChange={(e) => setAddress(e.target.value)}
          />
          <Field
            label="The agent’s telephone number"
            type="tel"
            value={phone}
            onChange={(e) => setPhone(e.target.value)}
          />
          <Field
            label="The agent’s email address"
            type="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {saved && <Notice tone="success">Saved.</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          Save
        </Button>
      </div>
    </form>
  );
}
