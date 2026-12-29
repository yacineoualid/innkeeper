// SPDX-License-Identifier: AGPL-3.0-only

/** What programs of others can call (ADR-0057), as far as the page reads the OpenAPI document. */
export interface Document {
  paths: Record<string, Record<string, Operation>>;
  components: { schemas: Record<string, Schema> };
}

export interface Operation {
  operationId: string;
  tags: string[];
  summary: string;
  description?: string;
  "x-innkeeper-needs": { area: string; level: string; for: string[] };
  parameters?: Parameter[];
  requestBody?: Content;
  responses: Record<string, Content>;
}

export interface Parameter {
  name: string;
  in: "path" | "query" | "header";
  required?: boolean;
  description?: string;
  schema: Schema;
}

interface Content {
  content: { "application/json": { schema: Schema } };
}

export interface Schema {
  $ref?: string;
  type?: string;
  format?: string;
  contentEncoding?: string;
  description?: string;
  enum?: string[];
  items?: Schema;
  properties?: Record<string, Schema>;
  additionalProperties?: Schema;
}

export interface Call extends Operation {
  verb: string;
  path: string;
}

/** Whose program is to call something. */
export type Whose = "host" | "reseller" | "customer";

/** The calls by area, in the order of their paths, as far as they are for somebody and fit a search. */
export function callsOf(doc: Document, whose: Whose, search = "") {
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  const all = Object.entries(doc.paths).flatMap(([path, verbs]) =>
    Object.entries(verbs).map(([verb, o]): Call => ({ ...o, verb: verb.toUpperCase(), path })),
  );
  const areas = new Map<string, Call[]>();
  for (const c of all.sort((a, b) => a.path.localeCompare(b.path) || order(a) - order(b))) {
    if (!c["x-innkeeper-needs"].for.includes(whose)) continue;
    const area = c.tags[0] ?? "";
    const text = `${c.verb} ${c.path} ${c.summary} ${area} ${c.operationId}`.toLowerCase();
    if (words.every((w) => text.includes(w))) areas.set(area, [...(areas.get(area) ?? []), c]);
  }
  return [...areas].sort(([a], [b]) => a.localeCompare(b));
}

const verbs = ["GET", "POST", "PUT", "PATCH", "DELETE"];
const order = (c: Call) => verbs.indexOf(c.verb);

/** The schema that a reference leads to, or the schema itself. */
export function resolve(doc: Document, s: Schema): Schema {
  const name = s.$ref?.split("/").at(-1);
  return (name && doc.components.schemas[name]) || s;
}

/** The fields of an object, or of the objects in a list. */
export function fieldsOf(doc: Document, s: Schema): Record<string, Schema> {
  const of = resolve(doc, s);
  if (of.items) return fieldsOf(doc, of.items);
  if (of.additionalProperties) return fieldsOf(doc, of.additionalProperties);
  return of.properties ?? {};
}

/** What a value is, in a word or two. */
export function typeOf(doc: Document, s: Schema): string {
  if (s.items) return `list of ${typeOf(doc, s.items)}`;
  if (s.additionalProperties) return `${typeOf(doc, s.additionalProperties)} by name`;
  if (s.$ref) return s.$ref.split("/").at(-1) ?? "";
  if (s.format === "date-time") return "time";
  if (s.contentEncoding === "base64") return "file, in base64";
  if (s.type === "string" && s.format === "int64") return "whole number, as text";
  if (s.type === "string") return "text";
  if (s.type === "boolean") return "true or false";
  if (s.type === "integer") return "whole number";
  return s.type ?? "anything";
}

/** The values that one can choose from, if it is one of a few. */
export function choicesOf(doc: Document, s: Schema): string[] {
  const of = resolve(doc, s.items ?? s);
  return (of.enum ?? []).filter((v) => !v.endsWith("_UNSPECIFIED"));
}

/** A call as somebody types it, with the key in a variable. */
export function example(c: Call, url: string, doc: Document): string {
  const lines = [
    `curl${c.verb === "GET" ? "" : ` -X ${c.verb}`} '${url}${c.path}'`,
    `-H "Authorization: Bearer $KEY"`,
  ];
  const body = c.requestBody?.content["application/json"].schema;
  if (body) {
    const fields = Object.entries(fieldsOf(doc, body)).slice(0, 3);
    const some = Object.fromEntries(fields.map(([name, s]) => [name, sample(doc, s)]));
    lines.push(`-H 'Content-Type: application/json'`, `-d '${JSON.stringify(some)}'`);
  }
  return lines.join(" \\\n  ");
}

function sample(doc: Document, s: Schema): unknown {
  if (s.items) return [];
  const choice = choicesOf(doc, s)[0];
  if (choice) return choice;
  if (s.$ref || s.type === "object") return {};
  if (s.type === "boolean") return true;
  if (s.type === "integer") return 1;
  return "…";
}
