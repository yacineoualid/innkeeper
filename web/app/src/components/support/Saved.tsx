// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BesideService, type SavedAnswer } from "@innkeeper/api";
import { Button, Card, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useSide } from "../../lib/side.tsx";
import { useAction } from "../domains/useAction.ts";

const languages: Record<string, string> = { en: "English", de: "German" };

/** The words that are put in for each ticket. */
export const words = {
  "{name}": "whoever asked",
  "{customer}": "the customer",
  "{number}": "the ticket's number",
  "{project}": "the project",
};
export const wordsHint = `These are put in for each ticket: ${Object.entries(words)
  .map(([word, what]) => `${word} for ${what}`)
  .join(", ")}.`;

/** Puts one of the saved answers into what somebody writes. */
export function PutIn({
  ticketId,
  text,
  onText,
}: {
  /** Whose words are put in. Empty: they stay as they are. */
  ticketId: string;
  text: string;
  onText: (text: string) => void;
}) {
  const { resellerId } = useSide();
  const { data } = useQuery(BesideService.method.listSavedAnswers, { ticketId, resellerId });
  const answers = data?.answers ?? [];
  if (answers.length === 0) return null;
  return (
    <SelectField
      label="Put in a saved answer"
      className="sm:max-w-80"
      value=""
      onChange={(e) => {
        const a = answers.find((x) => x.id === e.target.value);
        if (a) onText(text.trim() ? `${text.trimEnd()}\n\n${a.text}` : a.text);
      }}
    >
      <option value="">Choose…</option>
      {answers.map((a) => (
        <option key={a.id} value={a.id}>
          {a.name} ({languages[a.language] ?? a.language})
        </option>
      ))}
    </SelectField>
  );
}

/** The words that nobody has put in, as nobody knows them. */
export function leftIn(text: string): string[] {
  return Object.keys(words).filter((w) => text.includes(w));
}

/** The answers that the staff write often, or a reseller's people. */
export function SavedAnswers() {
  const { resellerId } = useSide();
  const { data, error, refetch } = useQuery(BesideService.method.listSavedAnswers, { resellerId });
  const [open, setOpen] = useState<string>();
  const answers = data?.answers ?? [];
  const done = async () => {
    setOpen(undefined);
    await refetch();
  };
  return (
    <Card
      title="Saved answers"
      description="What you write often. You put them into an answer with a click, and change there what does not fit."
      actions={open !== "" && <Button onClick={() => setOpen("")}>Write one…</Button>}
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {open === "" && <Edit onDone={done} onCancel={() => setOpen(undefined)} />}
        {data && answers.length === 0 && open !== "" && (
          <p className="text-fg-muted">There are none yet.</p>
        )}
        {answers.length > 0 && (
          <ul aria-label="Saved answers" className="divide-y divide-line">
            {answers.map((a) => (
              <li key={a.id} className="flex flex-col gap-2 py-3 text-sm">
                {open === a.id ? (
                  <Edit answer={a} onDone={done} onCancel={() => setOpen(undefined)} />
                ) : (
                  <>
                    <div className="flex flex-wrap items-center gap-3">
                      <span className="font-medium break-words">{a.name}</span>
                      <span className="text-fg-muted">{languages[a.language] ?? a.language}</span>
                      <Button
                        size="sm"
                        aria-label={`Change ${a.name}…`}
                        onClick={() => setOpen(a.id)}
                      >
                        Change…
                      </Button>
                    </div>
                    <p className="line-clamp-2 break-words whitespace-pre-line text-fg-muted">
                      {a.text}
                    </p>
                  </>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function Edit({
  answer: a,
  onDone,
  onCancel,
}: {
  answer?: SavedAnswer;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const { resellerId, staff } = useSide();
  const client = createClient(BesideService, useTransport());
  const [name, setName] = useState(a?.name ?? "");
  const [language, setLanguage] = useState(a?.language ?? "en");
  const [text, setText] = useState(a?.text ?? "");
  const { busy, error, run } = useAction(onDone);
  const title = a ? `Change ${a.name}` : "A new answer";
  return (
    <form
      aria-label={title}
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void run("save", () =>
          client.saveSavedAnswer({
            answer: { id: a?.id ?? "", name, language, text },
            resellerId,
          }),
        );
      }}
      className="flex flex-col gap-4"
    >
      <div className="grid items-start gap-4 sm:grid-cols-[1fr_auto]">
        <Field
          label="Name"
          hint={`Only ${staff ? "the staff read" : "your team reads"} it.`}
          required
          maxLength={100}
          autoComplete="off"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <SelectField
          label="Language"
          value={language}
          onChange={(e) => setLanguage(e.target.value)}
        >
          {Object.entries(languages).map(([k, l]) => (
            <option key={k} value={k}>
              {l}
            </option>
          ))}
        </SelectField>
      </div>
      <TextArea
        label="Text"
        hint={wordsHint}
        required
        rows={6}
        maxLength={20_000}
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={busy === "save"}>
          Save
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
        {a && (
          <Button
            busy={busy === "delete"}
            onClick={() =>
              void run("delete", () => client.deleteSavedAnswer({ id: a.id, resellerId }))
            }
          >
            Delete it
          </Button>
        )}
      </div>
    </form>
  );
}
