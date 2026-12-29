// SPDX-License-Identifier: AGPL-3.0-only

import { Badge, Card, cx, Field, Notice } from "@innkeeper/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  type Call,
  callsOf,
  choicesOf,
  type Document,
  example,
  fieldsOf,
  type Parameter,
  type Schema,
  typeOf,
  type Whose,
} from "../../lib/openapi.ts";

const address = "/api/v1/openapi.json";

async function load(): Promise<Document> {
  const res = await fetch(address);
  if (!res.ok) throw new Error("The description could not be loaded. Try again.");
  return res.json();
}

/** What programs can call, out of the description that tools read, too (ADR-0057). */
export function Interface({ whose }: { whose: Whose }) {
  const { data, error } = useQuery({ queryKey: [address], queryFn: load, staleTime: Infinity });
  const [search, setSearch] = useState("");
  const url = `${window.location.origin}/api/v1`;
  const areas = data ? callsOf(data, whose, search) : [];
  return (
    <div className="flex flex-col gap-6">
      <Card title="How it works">
        <div className="flex flex-col gap-2 text-sm">
          <p>
            All paths are below <Mono>{url}</Mono>. The key stands in the header{" "}
            <Mono>Authorization</Mono>, after the word <Mono>Bearer</Mono>. What is sent and what
            comes back is JSON.
          </p>
          <p>
            Tools for many languages make a client out of{" "}
            <a href={address} className="underline underline-offset-4">
              the same description in OpenAPI
            </a>
            .
          </p>
          <p>
            With a header <Mono>Idempotency-Key</Mono>, a call that comes twice is done once. So a
            program that heard no answer can ask again.
          </p>
          <p>
            A program must not mind fields that it does not know: new ones come without notice. What
            is there stays.
          </p>
        </div>
      </Card>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!data && !error && <p className="text-fg-muted">Loading…</p>}
      {data && (
        <Field
          label="Find"
          type="search"
          hint="A path, or a word such as backup"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
      )}
      {data && areas.length === 0 && (
        <p className="text-fg-muted">There is nothing with these words.</p>
      )}
      {data &&
        areas.map(([area, calls]) => (
          <Card key={area} title={area}>
            <ul aria-label={area} className="divide-y divide-line">
              {calls.map((c) => (
                <li key={c.operationId}>
                  <OneCall call={c} doc={data} url={url} whose={whose} />
                </li>
              ))}
            </ul>
          </Card>
        ))}
    </div>
  );
}

function Mono({ children }: { children: string }) {
  return <code className="rounded bg-canvas px-1 font-mono text-xs break-all">{children}</code>;
}

/** A line that opens. What is in it is only made once it is open: there are many. */
function Opens({
  line,
  children,
  className,
}: {
  line: React.ReactNode;
  children: () => React.ReactNode;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  return (
    <details className={className} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="cursor-pointer rounded-md outline-none focus-visible:ring-2 focus-visible:ring-focus">
        {line}
      </summary>
      {open && children()}
    </details>
  );
}

function OneCall({
  call: c,
  doc,
  url,
  whose,
}: {
  call: Call;
  doc: Document;
  url: string;
  whose: Whose;
}) {
  const needs = c["x-innkeeper-needs"];
  const body = c.requestBody?.content["application/json"].schema;
  const answer = c.responses["200"]?.content["application/json"].schema;
  const parts = (where: Parameter["in"]) => c.parameters?.filter((p) => p.in === where) ?? [];
  return (
    <Opens
      className="py-3"
      line={
        <span className="inline-flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <Badge tone={c.verb === "GET" ? "neutral" : c.verb === "DELETE" ? "warning" : "accent"}>
            {c.verb}
          </Badge>
          <span className="font-mono text-sm break-all">{c.path}</span>
          <span className="text-sm text-fg-muted">{c.summary}</span>
        </span>
      }
    >
      {() => (
        <div className="flex flex-col gap-4 pt-3 text-sm sm:ps-5">
          {c.description && <p className="whitespace-pre-line">{c.description}</p>}
          <p>
            Needs <strong>{needs.level}</strong> for {c.tags[0]}.
            {whose !== "reseller" &&
              !needs.for.includes("project") &&
              " It is not for a program of a single project."}
            {whose === "host" && !needs.for.includes("customer") && " Only for your own programs."}
          </p>
          <Values title="In the path" doc={doc} of={parts("path")} />
          <Values title="In the query" doc={doc} of={parts("query")} />
          {body && <Values title="What is sent" doc={doc} of={listed(fieldsOf(doc, body))} />}
          {answer && (
            <Values
              title="What comes back"
              doc={doc}
              of={listed(fieldsOf(doc, answer))}
              nothing="Nothing but that it was done."
            />
          )}
          <div>
            <p className="mb-1 font-medium">For example</p>
            {/* biome-ignore lint/a11y/noNoninteractiveTabindex: it scrolls, so the keyboard has to reach it */}
            <pre tabIndex={0} className="overflow-x-auto rounded-md bg-canvas p-3 text-xs">
              {example(c, url, doc)}
            </pre>
          </div>
        </div>
      )}
    </Opens>
  );
}

interface Value {
  name: string;
  schema: Schema;
  description?: string;
}

const listed = (fields: Record<string, Schema>): Value[] =>
  Object.entries(fields).map(([name, schema]) => ({ name, schema }));

function Values({
  title,
  doc,
  of,
  nothing,
}: {
  title: string;
  doc: Document;
  of: Value[];
  nothing?: string;
}) {
  if (of.length === 0 && !nothing) return null;
  return (
    <div>
      <p className="mb-1 font-medium">{title}</p>
      {of.length === 0 ? (
        <p className="text-fg-muted">{nothing}</p>
      ) : (
        <Fields doc={doc} of={of} label={title} />
      )}
    </div>
  );
}

function Fields({
  doc,
  of,
  label,
  inside,
}: {
  doc: Document;
  of: Value[];
  label: string;
  inside?: boolean;
}) {
  return (
    <ul
      aria-label={label}
      className={cx("flex flex-col gap-2", inside && "mt-2 border-s border-line ps-4")}
    >
      {of.map(({ name, schema, description = schema.description }) => {
        const choices = choicesOf(doc, schema);
        const fields = choices.length > 0 ? [] : listed(fieldsOf(doc, schema));
        const line = (
          <>
            <span className="font-mono text-xs font-medium">{name}</span>{" "}
            <span className="text-xs text-fg-muted">{typeOf(doc, schema)}</span>
          </>
        );
        return (
          <li key={name}>
            {fields.length > 0 ? (
              <Opens line={line}>
                {() => <Fields doc={doc} of={fields} label={name} inside />}
              </Opens>
            ) : (
              <p>{line}</p>
            )}
            {description && <p className="whitespace-pre-line">{description}</p>}
            {choices.length > 0 && (
              <p className="font-mono text-xs break-all text-fg-muted">{choices.join(", ")}</p>
            )}
          </li>
        );
      })}
    </ul>
  );
}
