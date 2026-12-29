// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  HelpEditorService,
  type PageSubject,
  PageSubject as Subject,
  type WrittenPage,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useBlocker } from "@tanstack/react-router";
import { type FormEvent, useRef, useState } from "react";
import { pageLanguages, pageSubjects } from "../../lib/answers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { Answer } from "../ai/Answer.tsx";
import { ForBrands } from "../brands/ForBrands.tsx";
import { useAction } from "../domains/useAction.ts";

/** What a new page begins with. In another language of one that is there, it has its slug. */
export interface Fresh {
  id?: undefined;
  language: string;
  slug?: string;
  title?: string;
  subject?: PageSubject;
  customersOnly?: boolean;
  brandIds?: string[];
  text?: string;
}

/** A page that somebody opens, or a new one. */
export type Begun = { id: string } | Fresh;

/** How large a picture may be. */
const largest = 2.5 * 1024 * 1024;

/** One help page, to write and to publish. */
export function PageForm({
  begun,
  onClose,
  onChange,
}: {
  begun: Begun;
  onClose: () => Promise<unknown>;
  onChange: () => Promise<unknown>;
}) {
  const [id, setId] = useState(begun.id ?? "");
  const { data, error, refetch } = useQuery(
    HelpEditorService.method.readWrittenPage,
    { id },
    { enabled: id !== "", staleTime: 0, gcTime: 0 },
  );
  if (error) {
    return (
      <div className="flex flex-col items-start gap-4">
        <Button onClick={() => void onClose()}>All help pages</Button>
        <Notice tone="danger">{errorMessage(error)}</Notice>
      </div>
    );
  }
  if (begun.id && !data?.page) return <p className="text-fg-muted">Loading…</p>;
  return (
    <Form
      begun={begun}
      page={data?.page}
      body={data?.text}
      onSaved={async (saved) => {
        setId(saved);
        await onChange();
        if (id) await refetch();
      }}
      onClose={onClose}
    />
  );
}

function Form({
  begun,
  page,
  body,
  onSaved,
  onClose,
}: {
  begun: Begun;
  /** Undefined for one that is not saved yet. */
  page: WrittenPage | undefined;
  body: string | undefined;
  onSaved: (id: string) => Promise<unknown>;
  onClose: () => Promise<unknown>;
}) {
  const client = createClient(HelpEditorService, useTransport());
  const fresh = begun.id === undefined ? begun : undefined;
  const [language, setLanguage] = useState(page?.page?.language ?? fresh?.language ?? "en");
  const [title, setTitle] = useState(page?.page?.title ?? fresh?.title ?? "");
  const [subject, setSubject] = useState(page?.page?.subject ?? fresh?.subject ?? Subject.SITES);
  const [customersOnly, setCustomersOnly] = useState(
    page?.page?.customersOnly ?? fresh?.customersOnly ?? false,
  );
  const [brandIds, setBrandIds] = useState(page?.brandIds ?? fresh?.brandIds ?? []);
  const [text, setText] = useState(body ?? fresh?.text ?? "");
  const now = JSON.stringify([title, subject, customersOnly, brandIds, text]);
  // As it was when it was read or saved the last time.
  const [kept, setKept] = useState(now);
  const [saved, setSaved] = useState(false);
  const [asked, setAsked] = useState<"delete" | "leave">();
  const changed = now !== kept;
  // Also with a link beside the page, or the browser's button.
  const away = useBlocker({
    shouldBlockFn: () => changed,
    enableBeforeUnload: () => changed,
    withResolver: true,
  });
  const [wrong, setWrong] = useState<string>();
  const field = useRef<HTMLTextAreaElement>(null);
  const { busy, error, run } = useAction(async () => undefined);
  const id = page?.id ?? "";

  const change = <T,>(set: (v: T) => void) => {
    return (v: T) => {
      set(v);
      setSaved(false);
    };
  };

  async function save(): Promise<string> {
    const res = await client.savePage({
      id,
      slug: id ? "" : (fresh?.slug ?? ""),
      language,
      subject,
      title,
      text,
      customersOnly,
      brandIds,
    });
    return res.id;
  }

  async function add(file: File) {
    setWrong(undefined);
    if (file.size > largest) {
      setWrong("A picture can have 2.5 MB at most. Make it smaller first.");
      return;
    }
    await run("picture", async () => {
      const content = new Uint8Array(await file.arrayBuffer());
      const res = await client.addPagePicture({ content });
      const at = field.current?.selectionStart ?? text.length;
      const before = text.slice(0, at).trimEnd();
      const shown = `![What one sees here](picture:${res.id})`;
      change(setText)(
        [before, shown, text.slice(at).trimStart()].filter((part) => part !== "").join("\n\n"),
      );
    });
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col items-start gap-3">
        <Button onClick={() => (changed ? setAsked("leave") : void onClose())}>
          All help pages
        </Button>
        {(asked === "leave" || away.status === "blocked") && (
          <Notice tone="warning" title="Leave without saving?">
            <div className="mt-2 flex flex-wrap gap-3">
              <Button
                variant="danger"
                onClick={() => (away.status === "blocked" ? away.proceed() : void onClose())}
              >
                Leave it as it was
              </Button>
              <Button
                onClick={() => {
                  setAsked(undefined);
                  away.reset?.();
                }}
              >
                Go on writing
              </Button>
            </div>
          </Notice>
        )}
      </div>
      <div className="grid gap-6 xl:grid-cols-2 xl:items-start">
        <Card title={page ? "Change a page" : "A new page"}>
          <form
            aria-label={page ? "Change a page" : "A new page"}
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void run("save", async () => {
                const id = await save();
                setKept(now);
                await onSaved(id);
                setSaved(true);
              });
            }}
            className="flex flex-col gap-4"
          >
            <div className="flex flex-wrap items-center gap-2 text-sm">
              {page?.publishedAt ? (
                <Badge tone="success">Published</Badge>
              ) : (
                <Badge tone="neutral">Draft</Badge>
              )}
              {page?.publishedAt && (
                <a
                  href={`/store/help/${page.page?.slug}?language=${language}`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="underline underline-offset-4"
                >
                  Open it as others see it
                </a>
              )}
            </div>
            <div className="grid items-start gap-4 sm:grid-cols-2">
              <SelectField
                label="Language"
                disabled={!!page || fresh?.slug !== undefined}
                value={language}
                onChange={(e) => change(setLanguage)(e.target.value)}
              >
                {Object.entries(pageLanguages).map(([k, l]) => (
                  <option key={k} value={k}>
                    {l}
                  </option>
                ))}
              </SelectField>
              <SelectField
                label="About"
                value={subject}
                onChange={(e) => change(setSubject)(Number(e.target.value) as PageSubject)}
              >
                {pageSubjects.map(([s, name]) => (
                  <option key={s} value={s}>
                    {name}
                  </option>
                ))}
              </SelectField>
            </div>
            <Field
              label="Title"
              hint="As somebody would say it who has the problem."
              required
              maxLength={150}
              autoComplete="off"
              value={title}
              onChange={(e) => change(setTitle)(e.target.value)}
            />
            <TextArea
              ref={field}
              label="Text"
              hint={
                "## makes a heading, - a point of a list, 1. a numbered one, **bold** words, `code`, and [words](https://…) a link."
              }
              required
              rows={18}
              maxLength={50_000}
              value={text}
              onChange={(e) => change(setText)(e.target.value)}
            />
            <div className="flex flex-col items-start gap-2">
              <label className="inline-flex cursor-pointer items-center rounded-md border border-line-strong px-3 py-1.5 text-sm font-medium focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus">
                {busy === "picture" ? "Adding the picture…" : "Add a picture…"}
                <input
                  type="file"
                  accept="image/png,image/jpeg,image/gif,image/webp"
                  disabled={busy !== ""}
                  className="sr-only"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = "";
                    if (file) void add(file);
                  }}
                />
              </label>
              {wrong && <Notice tone="danger">{wrong}</Notice>}
            </div>
            <Checkbox
              label="For customers only"
              hint="Without it, everybody can read the page, and search engines find it."
              checked={customersOnly}
              onChange={(e) => change(setCustomersOnly)(e.target.checked)}
            />
            <ForBrands value={brandIds} onChange={change(setBrandIds)} />
            {error && <Notice tone="danger">{error}</Notice>}
            {saved && <Notice tone="success">Saved.</Notice>}
            <div className="flex flex-wrap gap-3">
              <Button type="submit" variant="primary" busy={busy === "save"}>
                Save
              </Button>
              {page?.publishedAt ? (
                <Button
                  busy={busy === "publish"}
                  onClick={() =>
                    void run("publish", async () => {
                      await client.publishPage({ id, published: false });
                      await onSaved(id);
                    })
                  }
                >
                  Make it a draft again
                </Button>
              ) : (
                <Button
                  busy={busy === "publish"}
                  disabled={!title.trim() || !text.trim()}
                  onClick={() =>
                    void run("publish", async () => {
                      const id = await save();
                      setKept(now);
                      await client.publishPage({ id, published: true });
                      await onSaved(id);
                    })
                  }
                >
                  Save and publish
                </Button>
              )}
              {page && asked !== "delete" && (
                <Button onClick={() => setAsked("delete")}>Delete it…</Button>
              )}
            </div>
            {asked === "delete" && (
              <Notice tone="warning" title="Delete this page?">
                <p>It is gone at once, in this language. Links to it lead nowhere then.</p>
                <div className="mt-3 flex flex-wrap gap-3">
                  <Button
                    variant="danger"
                    busy={busy === "delete"}
                    onClick={() => void run("delete", () => client.deletePage({ id }), onClose)}
                  >
                    Delete the page
                  </Button>
                  <Button onClick={() => setAsked(undefined)}>Keep it</Button>
                </div>
              </Notice>
            )}
          </form>
        </Card>
        <Card title="How it looks">
          <article lang={language} className="flex min-w-0 flex-col gap-4">
            <h2 className="text-2xl font-semibold tracking-tight break-words">
              {title || "The title"}
            </h2>
            <Answer text={text} rich={{ query: `?language=${language}` }} />
          </article>
        </Card>
      </div>
    </div>
  );
}
