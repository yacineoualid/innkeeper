// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type SiteAccess, SiteAccessKind, SiteAccessSchema } from "@innkeeper/api";
import { Button, Card, Field, SelectField, TextArea } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { accessChoices, describeAccess, splitList } from "../../lib/siterules.ts";
import type { RulesPart } from "./SiteRules.tsx";

/** Who may come in to a site, or to a path in it. */
export function SiteAccessCard({ site, rules, canManage, busy, save }: RulesPart) {
  // The rule that is changed, or "new".
  const [form, setForm] = useState<SiteAccess | "new">();
  const { access } = rules;
  return (
    <Card
      title="Who may come in"
      actions={
        canManage && (
          <Button variant="primary" onClick={() => setForm("new")}>
            <Plus aria-hidden size={14} />
            Add a rule
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          Without a rule, everybody may. One for a path holds for all below it.
        </p>
        {form && (
          <AccessForm
            key={form === "new" ? "new" : `${form.path} ${form.kind}`}
            rule={form === "new" ? undefined : form}
            busy={busy}
            onCancel={() => setForm(undefined)}
            onSave={async (rule) => {
              const next =
                form === "new" ? [...access, rule] : access.map((a) => (a === form ? rule : a));
              if (await save({ access: next })) setForm(undefined);
            }}
          />
        )}
        {access.length > 0 && (
          <ul aria-label={`Who may come in to ${site.name}`} className="divide-y divide-line">
            {access.map((a, i) => (
              <li
                // Two rules for addresses may have the same path.
                // biome-ignore lint/suspicious/noArrayIndexKey: they have no other name
                key={`${i} ${a.path}`}
                className="flex flex-wrap items-center justify-between gap-3 py-2"
              >
                <div className="min-w-48 flex-1">
                  <h3 className="font-mono font-medium break-all">
                    {a.path === "/" ? "The whole site" : a.path}
                  </h3>
                  <p className="break-words text-fg-muted">{describeAccess(a)}</p>
                </div>
                {canManage && (
                  <div className="flex flex-wrap gap-2">
                    {a.kind !== SiteAccessKind.EVERYBODY && (
                      <Button
                        aria-label={`Change the rule for ${a.path}`}
                        disabled={busy}
                        onClick={() => setForm(a)}
                      >
                        Change
                      </Button>
                    )}
                    <Button
                      aria-label={`Remove the rule for ${a.path}`}
                      disabled={busy}
                      onClick={() => void save({ access: access.filter((o) => o !== a) })}
                    >
                      Remove
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

interface Person {
  name: string;
  password: string;
  /** Has a password already, which stays if the field is empty. */
  known: boolean;
}

function AccessForm({
  rule,
  busy,
  onCancel,
  onSave,
}: {
  rule?: SiteAccess;
  busy: boolean;
  onCancel: () => void;
  onSave: (rule: SiteAccess) => Promise<void>;
}) {
  const [path, setPath] = useState(rule?.path ?? "/");
  const [kind, setKind] = useState(rule?.kind ?? SiteAccessKind.PASSWORD);
  const [people, setPeople] = useState<Person[]>(
    rule && rule.users.length > 0
      ? rule.users.map((u) => ({ name: u.name, password: "", known: true }))
      : [{ name: "", password: "", known: false }],
  );
  const [networks, setNetworks] = useState(rule?.networks.join("\n") ?? "");
  const [problem, setProblem] = useState<string>();
  const change = (i: number, part: Partial<Person>) =>
    setPeople(people.map((p, j) => (i === j ? { ...p, ...part } : p)));

  async function submit(e: FormEvent) {
    e.preventDefault();
    const named = people.filter((p) => p.name.trim() !== "" || p.password !== "");
    const addresses = splitList(networks);
    let found: string | undefined;
    if (!path.trim().startsWith("/")) found = "Enter a path that starts with /, or / alone.";
    else if (kind === SiteAccessKind.PASSWORD && named.length === 0) found = "Enter a name.";
    else if (kind === SiteAccessKind.PASSWORD && named.some((p) => !p.known && !p.password))
      found = "Each new name needs a password.";
    else if (
      (kind === SiteAccessKind.ONLY_FROM || kind === SiteAccessKind.NEVER_FROM) &&
      addresses.length === 0
    )
      found = "Enter at least one address.";
    setProblem(found);
    if (found) return;
    await onSave(
      create(SiteAccessSchema, {
        path: path.trim(),
        kind,
        users:
          kind === SiteAccessKind.PASSWORD
            ? named.map(({ name, password }) => ({ name, password }))
            : [],
        networks:
          kind === SiteAccessKind.ONLY_FROM || kind === SiteAccessKind.NEVER_FROM ? addresses : [],
      }),
    );
  }

  const choice = accessChoices.find((c) => c.kind === kind);
  return (
    <form
      aria-label={rule ? `Change the rule for ${rule.path}` : "New rule"}
      noValidate
      onSubmit={(e) => void submit(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Path"
          hint="/ is the whole site."
          value={path}
          // Passwords are kept for the path that they were made for.
          disabled={rule !== undefined}
          onChange={(e) => setPath(e.target.value)}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
        <SelectField
          label="Who may come in"
          hint={choice?.hint}
          value={String(kind)}
          disabled={rule !== undefined}
          onChange={(e) => setKind(Number(e.target.value))}
        >
          {accessChoices.map((c) => (
            <option key={c.kind} value={c.kind}>
              {c.label}
            </option>
          ))}
        </SelectField>
      </div>
      {kind === SiteAccessKind.PASSWORD && (
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 font-medium">Names and passwords</legend>
          {people.map((p, i) => (
            <div
              // biome-ignore lint/suspicious/noArrayIndexKey: they are added at the end and have no other name
              key={i}
              className="flex flex-wrap items-end gap-3"
            >
              <Field
                label={`Name ${i + 1}`}
                value={p.name}
                disabled={p.known}
                onChange={(e) => change(i, { name: e.target.value })}
                autoCapitalize="none"
                autoComplete="off"
                spellCheck={false}
              />
              <Field
                label={`Password ${i + 1}`}
                type="password"
                value={p.password}
                onChange={(e) => change(i, { password: e.target.value })}
                placeholder={p.known ? "Stays as it is" : "8 characters or more"}
                autoComplete="new-password"
              />
              {people.length > 1 && (
                <Button
                  aria-label={`Remove name ${i + 1}`}
                  onClick={() => setPeople(people.filter((_, j) => j !== i))}
                >
                  Remove
                </Button>
              )}
            </div>
          ))}
          <div>
            <Button
              disabled={people.length >= 20}
              onClick={() => setPeople([...people, { name: "", password: "", known: false }])}
            >
              Another name
            </Button>
          </div>
        </fieldset>
      )}
      {(kind === SiteAccessKind.ONLY_FROM || kind === SiteAccessKind.NEVER_FROM) && (
        <TextArea
          label="Addresses"
          hint="One on each line: 203.0.113.7, or a whole network such as 203.0.113.0/24 or 2001:db8::/32."
          value={networks}
          onChange={(e) => setNetworks(e.target.value)}
          rows={4}
          autoCapitalize="none"
          spellCheck={false}
        />
      )}
      {problem && (
        <p role="alert" className="text-danger">
          {problem}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {rule ? "Save" : "Add the rule"}
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
