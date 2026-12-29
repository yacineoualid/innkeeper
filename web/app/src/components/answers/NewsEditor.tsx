// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  NewsEditorService,
  NewsReaders,
  type NewsServer,
  NewsState,
  type WrittenNews,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  ChoiceGroup,
  EmptyState,
  Field,
  Notice,
  SelectField,
  TextArea,
  type Tone,
} from "@innkeeper/ui";
import { Megaphone } from "lucide-react";
import { type FormEvent, useState } from "react";
import { pageLanguages } from "../../lib/answers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { fromField, toField } from "../../lib/localTime.ts";
import { Answer } from "../ai/Answer.tsx";
import { ForBrands, useForBrands } from "../brands/ForBrands.tsx";
import { useAction } from "../domains/useAction.ts";

const states: Record<NewsState, { label: string; tone: Tone }> = {
  [NewsState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [NewsState.DRAFT]: { label: "Draft", tone: "neutral" },
  [NewsState.COMING]: { label: "Comes later", tone: "info" },
  [NewsState.SHOWN]: { label: "Shown now", tone: "success" },
  [NewsState.OVER]: { label: "Over", tone: "neutral" },
};

const customers = (n: number) => (n === 1 ? "one customer" : `${n} customers`);

/** The host's news, for the staff who write it (ADR-0055, decisions 8 to 10). */
export function NewsEditor() {
  const client = createClient(NewsEditorService, useTransport());
  const { data, error, refetch } = useQuery(NewsEditorService.method.listWrittenNews, {});
  const [open, setOpen] = useState<string>();
  const [asked, setAsked] = useState<string>();
  const forBrands = useForBrands();
  const action = useAction(async () => {
    setOpen(undefined);
    setAsked(undefined);
    await refetch();
  });
  const servers = data?.servers ?? [];
  const news = data?.news ?? [];
  const one = news.find((n) => n.id === open);
  if (data && open !== undefined && (open === "" || one)) {
    return (
      <Form
        key={open}
        news={one}
        servers={servers}
        emails={data.emails}
        action={action}
        onCancel={() => setOpen(undefined)}
      />
    );
  }
  return (
    <Card
      title="News"
      description="Such as a new version of PHP, or a holiday. It stands on the first page of the panel until somebody has read it."
      actions={
        <Button variant="primary" onClick={() => setOpen("")}>
          Write news…
        </Button>
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {action.error && <Notice tone="danger">{action.error}</Notice>}
      {!data && !error && <p className="text-fg-muted">Loading…</p>}
      {data && news.length === 0 && (
        <EmptyState icon={<Megaphone size={28} />} title="No news yet">
          News is for everybody, for your customers, or for those on one server.
        </EmptyState>
      )}
      {news.length > 0 && (
        <ul aria-label="News" className="divide-y divide-line">
          {news.map((n) => {
            const title = n.texts[0]?.title ?? "";
            return (
              <li key={n.id} className="flex flex-col gap-2 py-3 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium break-words">{title}</span>
                  <Badge tone={states[n.state].tone}>{states[n.state].label}</Badge>
                </div>
                <p className="break-words text-fg-muted">
                  {about(n, servers, forBrands(n.brandIds))}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" aria-label={`Change ${title}…`} onClick={() => setOpen(n.id)}>
                    Change…
                  </Button>
                  {asked !== n.id ? (
                    <Button
                      size="sm"
                      aria-label={`Delete ${title}…`}
                      onClick={() => setAsked(n.id)}
                    >
                      Delete…
                    </Button>
                  ) : (
                    <>
                      <Button
                        size="sm"
                        variant="danger"
                        busy={action.busy === n.id}
                        aria-label={`Delete it: ${title}`}
                        onClick={() => void action.run(n.id, () => client.deleteNews({ id: n.id }))}
                      >
                        Delete it
                      </Button>
                      <Button size="sm" onClick={() => setAsked(undefined)}>
                        Keep it
                      </Button>
                    </>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

/** For whom news is, when it is shown, and whether it went out by email. */
function about(n: WrittenNews, servers: NewsServer[], whose?: string): string {
  const server = servers.find((s) => s.id === n.serverId)?.name ?? "a server that is gone";
  const whom = {
    [NewsReaders.UNSPECIFIED]: "",
    [NewsReaders.EVERYBODY]: "For everybody",
    [NewsReaders.CUSTOMERS]: "For customers",
    [NewsReaders.SERVER]: `For those on ${server}`,
  }[n.readers];
  return [
    whom,
    whose,
    n.texts.map((t) => pageLanguages[t.language]).join(" and "),
    n.shownFrom && `from ${formatTime(n.shownFrom)}`,
    n.shownUntil && `until ${formatTime(n.shownUntil)}`,
    n.emailedAt
      ? `sent to ${customers(n.emailedCustomers)} on ${formatTime(n.emailedAt)}`
      : n.email && (n.state === NewsState.OVER ? "it did not go out by email" : "also by email"),
  ]
    .filter(Boolean)
    .join(", ");
}

type When = "draft" | "now" | "at";

/** What news says in one language. */
interface Words {
  title: string;
  text: string;
}

function Form({
  news: n,
  servers,
  emails,
  action,
  onCancel,
}: {
  /** Undefined for new ones. */
  news: WrittenNews | undefined;
  servers: NewsServer[];
  /** Whether there is a relay for emails. */
  emails: boolean;
  action: ReturnType<typeof useAction>;
  onCancel: () => void;
}) {
  const client = createClient(NewsEditorService, useTransport());
  // For whom: a kind of readers, or a server.
  const [whom, setWhom] = useState(n ? n.serverId || String(n.readers) : "1");
  const [texts, setTexts] = useState<Record<string, Words>>(() =>
    n
      ? Object.fromEntries(n.texts.map((t) => [t.language, { title: t.title, text: t.text }]))
      : { en: { title: "", text: "" } },
  );
  const [when, setWhen] = useState<When>(n?.shownFrom ? "at" : n ? "draft" : "now");
  const [from, setFrom] = useState(toField(n?.shownFrom));
  const [until, setUntil] = useState(toField(n?.shownUntil));
  const [email, setEmail] = useState(n?.email ?? false);
  const [clean, setClean] = useState(n?.email ?? false);
  const [brandIds, setBrandIds] = useState(n?.brandIds ?? []);
  const server = servers.find((s) => s.id === whom);
  const sent = n?.emailedAt !== undefined;
  const there = Object.keys(pageLanguages).filter((l) => texts[l]);
  const missing = Object.keys(pageLanguages).filter((l) => !texts[l]);
  const byEmail = !!server && email;
  const change = (language: string, words: Partial<Words>) =>
    setTexts((all) => ({
      ...all,
      [language]: { title: "", text: "", ...all[language], ...words },
    }));

  function save(e: FormEvent) {
    e.preventDefault();
    // A time that nobody has touched keeps its seconds.
    const same = when === "at" && n?.shownFrom && from === toField(n.shownFrom);
    void action.run("save", () =>
      client.saveNews({
        withoutAdvertising: clean,
        now: when === "now",
        news: {
          id: n?.id ?? "",
          readers: server ? NewsReaders.SERVER : (Number(whom) as NewsReaders),
          serverId: server?.id ?? "",
          texts: there.map((language) => ({ language, ...texts[language] })),
          shownFrom: same ? n.shownFrom : when === "at" ? fromField(from) : undefined,
          shownUntil: when === "draft" ? undefined : fromField(until),
          email: byEmail,
          brandIds,
        },
      }),
    );
  }

  return (
    <div className="grid gap-6 xl:grid-cols-2 xl:items-start">
      <Card title={n ? "Change news" : "New news"}>
        <form
          aria-label={n ? "Change news" : "New news"}
          onSubmit={save}
          className="flex flex-col gap-5"
        >
          <SelectField
            label="For whom"
            disabled={sent}
            value={whom}
            onChange={(e) => setWhom(e.target.value)}
          >
            <option value={NewsReaders.EVERYBODY}>Everybody, in the shop too</option>
            <option value={NewsReaders.CUSTOMERS}>Your customers</option>
            {n?.serverId && !servers.some((s) => s.id === n.serverId) && (
              <option value={n.serverId}>Those on a server that is gone</option>
            )}
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                Those on {s.name} ({customers(s.customers)})
              </option>
            ))}
          </SelectField>
          <ForBrands value={brandIds} onChange={setBrandIds} disabled={sent} />
          {there.map((l) => (
            <fieldset key={l} className="flex flex-col gap-4 rounded-lg border border-line p-4">
              <legend className="px-1 text-sm font-medium">{pageLanguages[l]}</legend>
              <Field
                label="Title"
                aria-label={`Title in ${pageLanguages[l]}`}
                required
                maxLength={150}
                autoComplete="off"
                value={texts[l]?.title ?? ""}
                onChange={(e) => change(l, { title: e.target.value })}
              />
              <TextArea
                label="Text"
                aria-label={`Text in ${pageLanguages[l]}`}
                hint="With the same marks as help pages: **bold**, - for a list, [words](https://…) for a link."
                required
                rows={6}
                maxLength={20_000}
                value={texts[l]?.text ?? ""}
                onChange={(e) => change(l, { text: e.target.value })}
              />
              {there.length > 1 && (
                <div>
                  <Button
                    size="sm"
                    onClick={() => setTexts(({ [l]: _, ...rest }) => rest)}
                  >{`Leave ${pageLanguages[l]} out`}</Button>
                </div>
              )}
            </fieldset>
          ))}
          {missing.map((l) => (
            <div key={l}>
              <Button onClick={() => change(l, {})}>Write it in {pageLanguages[l]}, too</Button>
            </div>
          ))}
          <ChoiceGroup<When>
            legend="When it is shown"
            name="when"
            layout="grid"
            value={when}
            onChange={setWhen}
            choices={[
              ...(n?.shownFrom ? [] : [{ value: "now" as const, label: "From now on" }]),
              { value: "at", label: "From a time" },
              ...(sent ? [] : [{ value: "draft" as const, label: "Not yet: a draft" }]),
            ]}
          />
          {when !== "draft" && (
            <div className="grid items-start gap-4 sm:grid-cols-2">
              {when === "at" && (
                <Field
                  label="From"
                  type="datetime-local"
                  required
                  value={from}
                  onChange={(e) => setFrom(e.target.value)}
                />
              )}
              <Field
                label="Until"
                type="datetime-local"
                hint="May be empty: then it stays."
                value={until}
                onChange={(e) => setUntil(e.target.value)}
              />
            </div>
          )}
          {sent ? (
            <p className="text-sm text-fg-muted">
              It has gone out by email. What you change now is in the panel only.
            </p>
          ) : (
            server && (
              <div className="flex flex-col gap-3">
                <Checkbox
                  label="Send it by email, too"
                  hint={
                    emails
                      ? `To the owners of ${customers(server.customers)}, whichever emails they chose, once it is shown.`
                      : "There is no relay for emails. You enter one in the settings."
                  }
                  disabled={!emails}
                  checked={email}
                  onChange={(e) => setEmail(e.target.checked)}
                />
                {email && (
                  <Checkbox
                    label="There is no advertising in it"
                    hint="Your customers have not agreed to get that by email. Other products, offers, and asking for a review are advertising."
                    required
                    checked={clean}
                    onChange={(e) => setClean(e.target.checked)}
                  />
                )}
              </div>
            )
          )}
          {action.error && <Notice tone="danger">{action.error}</Notice>}
          <div className="flex flex-wrap gap-3">
            <Button type="submit" variant="primary" busy={action.busy === "save"}>
              Save
            </Button>
            <Button onClick={onCancel}>Cancel</Button>
          </div>
        </form>
      </Card>
      <Card title="How it looks">
        <div className="flex flex-col gap-6">
          {there.map((l) => (
            <article key={l} lang={l} className="flex min-w-0 flex-col gap-2">
              <h2 className="font-semibold break-words">{texts[l]?.title || "The title"}</h2>
              <Answer text={texts[l]?.text ?? ""} rich={{ query: `?language=${l}` }} />
            </article>
          ))}
        </div>
      </Card>
    </div>
  );
}
