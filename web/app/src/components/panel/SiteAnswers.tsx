// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { SiteErrorPagesSchema, SiteHeaderSchema, SiteKind } from "@innkeeper/api";
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { carefulHeaders } from "../../lib/siterules.ts";
import type { RulesPart } from "./SiteRules.tsx";

/** Headers that each answer of a site gets, or loses. */
export function SiteHeadersCard({ site, rules, canManage, busy, save }: RulesPart) {
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [problem, setProblem] = useState<string>();
  const { headers } = rules;
  const missing = carefulHeaders(headers);

  async function add(e: FormEvent) {
    e.preventDefault();
    setProblem(name.trim() ? undefined : "Enter a name, such as Referrer-Policy.");
    if (!name.trim()) return;
    const h = create(SiteHeaderSchema, { name: name.trim(), value: value.trim() });
    const others = headers.filter((o) => o.name.toLowerCase() !== h.name.toLowerCase());
    if (await save({ headers: [...others, h] })) {
      setName("");
      setValue("");
    }
  }

  return (
    <Card title="Headers">
      <div className="flex flex-col gap-4 text-sm">
        <p className="text-fg-muted">
          They tell browsers how to treat the site. What you set here comes in place of what the
          site itself says.
        </p>
        {headers.length > 0 && (
          <ul aria-label={`Headers of ${site.name}`} className="divide-y divide-line">
            {headers.map((h) => (
              <li key={h.name} className="flex flex-wrap items-center justify-between gap-3 py-2">
                <span className="min-w-48 flex-1 font-mono break-all">
                  {h.value ? `${h.name}: ${h.value}` : `${h.name} is taken out`}
                </span>
                {canManage && (
                  <Button
                    aria-label={`Remove ${h.name}`}
                    disabled={busy}
                    onClick={() => void save({ headers: headers.filter((o) => o !== h) })}
                  >
                    Remove
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {canManage && missing.length > 0 && (
          <div className="flex flex-wrap items-center gap-3">
            <Button
              disabled={busy}
              onClick={() => void save({ headers: [...headers, ...missing] })}
            >
              Make browsers more careful
            </Button>
            <p className="min-w-48 flex-1 text-fg-muted">
              Sets {missing.map((h) => h.name).join(", ")}. Browsers then use HTTPS for this site
              for a year, and other sites cannot show it in a frame.
            </p>
          </div>
        )}
        {canManage && (
          <form
            aria-label="New header"
            noValidate
            onSubmit={(e) => void add(e)}
            className="flex flex-wrap items-end gap-3 border-t border-line pt-4"
          >
            <Field
              label="Header"
              value={name}
              onChange={(e) => setName(e.target.value)}
              error={problem}
              placeholder="Referrer-Policy"
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
            />
            <Field
              label="Value"
              hint="Empty takes the header out of the answers."
              value={value}
              onChange={(e) => setValue(e.target.value)}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
            />
            <Button type="submit" busy={busy}>
              Set the header
            </Button>
          </form>
        )}
      </div>
    </Card>
  );
}

/** A site's own pages for errors. */
export function SiteErrorPagesCard({ site, rules, canManage, busy, save }: RulesPart) {
  const now = rules.errorPages;
  const [pages, setPages] = useState({
    notFound: now?.notFound ?? "",
    forbidden: now?.forbidden ?? "",
    broken: now?.broken ?? "",
  });
  const [saved, setSaved] = useState(false);
  const fields = [
    ["notFound", "Not found", "/404.html"],
    ["forbidden", "Not allowed", "/403.html"],
    // Apache answers for a PHP site, also when PHP does not.
    ...(site.kind === SiteKind.PHP ? [] : [["broken", "Does not answer", "/broken.html"] as const]),
  ] as const;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setSaved(false);
    const trimmed = Object.fromEntries(Object.entries(pages).map(([k, v]) => [k, v.trim()]));
    setSaved(await save({ errorPages: create(SiteErrorPagesSchema, trimmed) }));
  }

  return (
    <Card title="Pages for errors">
      <form
        aria-label="Pages for errors"
        noValidate
        onSubmit={(e) => void submit(e)}
        className="flex flex-col gap-4 text-sm"
      >
        <p className="text-fg-muted">
          HTML files of the site, by their paths below{" "}
          <span className="font-mono break-all">{site.documentRoot}</span>. What the site's own
          program says itself, such as WordPress, stays.
        </p>
        <div className="grid gap-3 sm:grid-cols-3">
          {fields.map(([key, label, example]) => (
            <Field
              key={key}
              label={label}
              value={pages[key]}
              disabled={!canManage}
              onChange={(e) => setPages({ ...pages, [key]: e.target.value })}
              placeholder={example}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
            />
          ))}
        </div>
        {saved && <Notice tone="success">Saved.</Notice>}
        {canManage && (
          <div>
            <Button type="submit" busy={busy}>
              Save the pages
            </Button>
          </div>
        )}
      </form>
    </Card>
  );
}
