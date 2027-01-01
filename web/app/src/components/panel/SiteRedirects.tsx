// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { SiteRedirectSchema } from "@innkeeper/api";
import { Badge, Button, Card, Field, SelectField, TextArea } from "@innkeeper/ui";
import { ArrowRight } from "lucide-react";
import { type FormEvent, useState } from "react";
import { parseRedirects } from "../../lib/siterules.ts";
import type { RulesPart } from "./SiteRules.tsx";

/** Paths of a site that lead elsewhere. */
export function SiteRedirectsCard({ site, rules, canManage, busy, save }: RulesPart) {
  const [form, setForm] = useState<"one" | "list">();
  const { redirects } = rules;
  return (
    <Card
      title="Where paths lead"
      actions={
        canManage && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setForm("list")}>Paste a list</Button>
            <Button variant="primary" onClick={() => setForm("one")}>
              Add a path
            </Button>
          </div>
        )
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          Such as an old address that leads to the new one, so that links from elsewhere still work.
        </p>
        {form === "one" && (
          <OneForm
            busy={busy}
            onCancel={() => setForm(undefined)}
            onSave={async (r) => {
              if (await save({ redirects: [...redirects, r] })) setForm(undefined);
            }}
          />
        )}
        {form === "list" && (
          <ListForm
            busy={busy}
            onCancel={() => setForm(undefined)}
            onSave={async (list) => {
              // A path that is there already leads to where the list says.
              const paths = new Set(list.map((r) => r.from));
              const kept = redirects.filter((r) => !paths.has(r.from));
              if (await save({ redirects: [...kept, ...list] })) setForm(undefined);
            }}
          />
        )}
        {redirects.length > 0 && (
          <ul
            aria-label={`Paths of ${site.name} that lead elsewhere`}
            className="divide-y divide-line"
          >
            {redirects.map((r) => (
              <li key={r.from} className="flex flex-wrap items-center justify-between gap-3 py-2">
                <span className="flex min-w-48 flex-1 flex-wrap items-center gap-2">
                  <span className="font-mono break-all">{r.from}</span>{" "}
                  <ArrowRight aria-label="leads to" role="img" size={14} />{" "}
                  <span className="font-mono break-all">{r.to}</span>{" "}
                  {r.forNow && <Badge tone="neutral">For now</Badge>}
                </span>
                {canManage && (
                  <Button
                    aria-label={`Remove ${r.from}`}
                    disabled={busy}
                    onClick={() => void save({ redirects: redirects.filter((o) => o !== r) })}
                  >
                    Remove
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

type Redirects = ReturnType<typeof parseRedirects>["redirects"];

function OneForm({
  busy,
  onCancel,
  onSave,
}: {
  busy: boolean;
  onCancel: () => void;
  onSave: (r: Redirects[number]) => Promise<void>;
}) {
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [forNow, setForNow] = useState(false);
  const [problems, setProblems] = useState<{ from?: string; to?: string }>({});

  async function submit(e: FormEvent) {
    e.preventDefault();
    const found = {
      from: from.trim().startsWith("/") ? undefined : "Enter a path that starts with /.",
      to: to.trim() ? undefined : "Enter where it leads.",
    };
    setProblems(found);
    if (found.from || found.to) return;
    await onSave(create(SiteRedirectSchema, { from: from.trim(), to: to.trim(), forNow }));
  }

  return (
    <form
      aria-label="New path"
      noValidate
      onSubmit={(e) => void submit(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Path"
          hint="Such as /old-page, or /shop/* with all below it."
          value={from}
          onChange={(e) => setFrom(e.target.value)}
          error={problems.from}
          placeholder="/old-page"
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label="Leads to"
          hint="A path, or an address elsewhere. With a * at its end, each page leads to its like."
          value={to}
          onChange={(e) => setTo(e.target.value)}
          error={problems.to}
          placeholder="/new-page"
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
      </div>
      <SelectField
        label="For how long"
        value={forNow ? "now" : "good"}
        onChange={(e) => setForNow(e.target.value === "now")}
      >
        <option value="good">For good: search engines take the new address</option>
        <option value="now">For now: the old address stays the right one</option>
      </SelectField>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Add the path
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function ListForm({
  busy,
  onCancel,
  onSave,
}: {
  busy: boolean;
  onCancel: () => void;
  onSave: (list: Redirects) => Promise<void>;
}) {
  const [text, setText] = useState("");
  const [problem, setProblem] = useState<string>();

  async function submit(e: FormEvent) {
    e.preventDefault();
    const read = parseRedirects(text);
    const found =
      read.problem ?? (read.redirects.length === 0 ? "Paste at least one line." : undefined);
    setProblem(found);
    if (!found) await onSave(read.redirects);
  }

  return (
    <form
      aria-label="A list of paths"
      noValidate
      onSubmit={(e) => void submit(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <TextArea
        label="Paths and where they lead"
        hint="One on each line, such as “/old /new”. Lines such as “Redirect 301 /old /new” from an .htaccess file work too."
        value={text}
        onChange={(e) => setText(e.target.value)}
        error={problem}
        rows={8}
        autoCapitalize="none"
        spellCheck={false}
      />
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Add these
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
