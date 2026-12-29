// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { HelpEditorService, type WrittenPage } from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { BookOpen } from "lucide-react";
import { type FormEvent, useState } from "react";
import { pageLanguages, pageSubjects } from "../../lib/answers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { sentence } from "../../lib/format.ts";
import { useForBrands } from "../brands/ForBrands.tsx";
import { useAction } from "../domains/useAction.ts";
import { FromTicket, type TicketAnswer } from "./FromTicket.tsx";
import { type Fresh, PageForm } from "./PageForm.tsx";

/** The host's help pages, for the staff who write them (ADR-0055). */
export function HelpEditor({
  pageId,
  from,
  onList,
}: {
  /** The page that is open. */
  pageId?: string;
  /** An answer in a ticket with which a new page begins. */
  from?: TicketAnswer;
  /** Goes back to the list. */
  onList: () => Promise<unknown>;
}) {
  const { data, error, refetch } = useQuery(HelpEditorService.method.listWrittenPages, {});
  const [open, setOpen] = useState<Fresh | "usual">();
  const pages = data?.pages ?? [];
  const close = async () => {
    setOpen(undefined);
    await onList();
    await refetch();
  };
  if (pageId) {
    return <PageForm key={pageId} begun={{ id: pageId }} onClose={close} onChange={refetch} />;
  }
  if (from) return <FromTicket from={from} onClose={close} onChange={refetch} />;
  if (open && open !== "usual") {
    return <PageForm begun={open} onClose={close} onChange={refetch} />;
  }
  return (
    <div className="flex flex-col gap-6">
      {open === "usual" && <Usual onDone={close} onCancel={() => setOpen(undefined)} />}
      <Card
        title="Help pages"
        description="What many ask, so that they need not ask you."
        actions={
          <div className="flex flex-wrap gap-3">
            {open !== "usual" && (
              <Button onClick={() => setOpen("usual")}>Pages that Innkeeper brings…</Button>
            )}
            <Button variant="primary" onClick={() => setOpen({ language: "en" })}>
              Write a page…
            </Button>
          </div>
        }
      >
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <p className="text-fg-muted">Loading…</p>}
        {data && pages.length === 0 && (
          <EmptyState icon={<BookOpen size={28} />} title="No help pages yet">
            Innkeeper brings twelve, in English and German. Take over what you like, and change it.
          </EmptyState>
        )}
        <div className="flex flex-col gap-6">
          {pageSubjects.map(([subject, name]) => {
            const slugs = [
              ...new Set(pages.filter((p) => p.page?.subject === subject).map((p) => slugOf(p))),
            ];
            if (slugs.length === 0) return null;
            return (
              <section key={subject} className="flex flex-col gap-2">
                <h3 className="font-medium">{name}</h3>
                <ul aria-label={name} className="divide-y divide-line">
                  {slugs.map((slug) => (
                    <OnePage
                      key={slug}
                      versions={pages.filter((p) => slugOf(p) === slug)}
                      onOpen={setOpen}
                    />
                  ))}
                </ul>
              </section>
            );
          })}
        </div>
      </Card>
    </div>
  );
}

const slugOf = (p: WrittenPage) => p.page?.slug ?? "";

/** A page with what there is of it in each language. */
function OnePage({
  versions,
  onOpen,
}: {
  versions: WrittenPage[];
  onOpen: (begun: Fresh) => void;
}) {
  const missing = Object.keys(pageLanguages).filter(
    (l) => !versions.some((v) => v.page?.language === l),
  );
  const [first] = versions;
  const forBrands = useForBrands();
  if (!first?.page) return null;
  const { slug, subject, customersOnly } = first.page;
  const whose = forBrands(first.brandIds);
  return (
    <li className="flex flex-col gap-2 py-3 text-sm">
      {versions.map((v) => (
        <div key={v.id} className="flex flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <Link
              to="/console/answers/{-$pageId}"
              params={{ pageId: v.id }}
              className="font-medium break-words underline-offset-4 hover:underline"
            >
              {v.page?.title}
            </Link>
            <span className="text-fg-muted">{pageLanguages[v.page?.language ?? ""]}</span>
            {v.publishedAt ? (
              <Badge tone="success">Published</Badge>
            ) : (
              <Badge tone="neutral">Draft</Badge>
            )}
            {v.page?.customersOnly && <Badge tone="neutral">For customers</Badge>}
            {whose && <Badge tone="neutral">{sentence(whose).replace(/\.$/, "")}</Badge>}
          </div>
          <p className="text-fg-muted">{countsOf(v)}</p>
        </div>
      ))}
      {missing.map((l) => (
        <div key={l}>
          <Button
            size="sm"
            aria-label={`Write it in ${pageLanguages[l]}, too…: ${first.page?.title}`}
            onClick={() =>
              onOpen({ language: l, slug, subject, customersOnly, brandIds: first.brandIds })
            }
          >
            Write it in {pageLanguages[l]}, too…
          </Button>
        </div>
      ))}
    </li>
  );
}

/** How often a page was read, and whether it helped. */
function countsOf(p: WrittenPage): string {
  if (!p.publishedAt && p.read === 0n) return p.asBrought ? "As Innkeeper brought it" : "";
  const said = p.helped + p.notHelped;
  return [
    p.read === 1n ? "read once" : `read ${p.read} times`,
    said > 0 && `it helped ${p.helped} of ${said} who said so`,
    p.asBrought && "as Innkeeper brought it",
  ]
    .filter(Boolean)
    .join(", ")
    .replace(/^r/, "R");
}

/** The pages that Innkeeper brings, to take over as drafts. */
function Usual({ onDone, onCancel }: { onDone: () => Promise<unknown>; onCancel: () => void }) {
  const client = createClient(HelpEditorService, useTransport());
  const { data, error: failed } = useQuery(HelpEditorService.method.listUsualPages, {});
  const [without, setWithout] = useState<string[]>([]);
  const { busy, error, run } = useAction(onDone);
  const languages = Object.keys(pageLanguages);
  const open = data?.pages.filter((p) => p.taken.length < languages.length) ?? [];
  const chosen = open.filter((p) => !without.includes(p.slug)).map((p) => p.slug);
  return (
    <Card
      title="Pages that Innkeeper brings"
      description="In English and German. They become drafts: read them, change what is different with you, and publish them."
    >
      <form
        aria-label="Pages that Innkeeper brings"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void run("take", () => client.takeUsualPages({ slugs: chosen }));
        }}
        className="flex flex-col gap-4"
      >
        {failed && <Notice tone="danger">{errorMessage(failed)}</Notice>}
        {data && open.length === 0 && <p>You have all of them.</p>}
        <div className="flex flex-col gap-2">
          {open.map((p) => (
            <Checkbox
              key={p.slug}
              label={p.titles.en ?? p.slug}
              hint={p.titles.de}
              checked={!without.includes(p.slug)}
              onChange={(e) =>
                setWithout((all) =>
                  e.target.checked ? all.filter((s) => s !== p.slug) : [...all, p.slug],
                )
              }
            />
          ))}
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap gap-3">
          <Button type="submit" variant="primary" busy={busy !== ""} disabled={chosen.length === 0}>
            {chosen.length === 1 ? "Take over one page" : `Take over ${chosen.length} pages`}
          </Button>
          <Button onClick={onCancel}>Cancel</Button>
        </div>
      </form>
    </Card>
  );
}
