// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type HelpPlace, HelpService, type HelpThing, TicketTopic } from "@innkeeper/api";
import { Button, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { useAsked } from "../../../lib/asked.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { topicLabels, topics } from "../../../lib/support.ts";
import { AddFiles, Secret, useAddedFiles } from "../Files.tsx";
import { Fitting } from "../Pages.tsx";
import { Trouble } from "../Trouble.tsx";

type Kind = "project" | "domain" | "bill";

/** What a ticket can be about: the kind in front, as each is another field of the request. */
function AllOf({ kind, label, things }: { kind: Kind; label: string; things: HelpThing[] }) {
  if (things.length === 0) return null;
  return (
    <optgroup label={label}>
      {things.map((t) => (
        <option key={t.id} value={`${kind} ${t.id}`}>
          {t.name}
        </option>
      ))}
    </optgroup>
  );
}

/**
 * One field that finds pages while somebody types. What it has is the question's subject, too: whoever finds
 * nothing goes on to ask, and types nothing twice (ADR-0082).
 */
export function Ask({ places, host }: { places: HelpPlace[]; host: string }) {
  const client = createClient(HelpService, useTransport());
  const queries = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState(0);
  const [topic, setTopic] = useState(TicketTopic.TROUBLE);
  const [thing, setThing] = useState(() => first(places[0]));
  const [subject, setSubject] = useState("");
  const [text, setText] = useState("");
  const [secret, setSecret] = useState("");
  const added = useAddedFiles();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const rest = useRef<HTMLDivElement>(null);
  useAsked("question", ({ fill = "" }) => {
    setSubject(fill);
    setOpen(true);
  });
  // Whoever asks goes on writing.
  useEffect(() => {
    if (open) rest.current?.querySelector("textarea")?.focus({ preventScroll: true });
  }, [open]);
  const place = places[at];
  if (!place) return null;
  const [kind, id = ""] = thing.split(" ") as [Kind | "", string?];
  const guest = place.customerId === "";

  async function ask(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!open) {
      setOpen(true);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const made = await client.askForHelp({
        customerId: place?.customerId,
        topic,
        subject,
        text,
        projectId: kind === "project" ? id : "",
        domainId: kind === "domain" ? id : "",
        billId: kind === "bill" ? id : "",
        fileIds: added.ids,
        secret,
      });
      await queries.invalidateQueries({ refetchType: "none" });
      await navigate({ to: "/panel/help/$ticketId", params: { ticketId: made.id } });
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="Ask for help"
      onSubmit={ask}
      className="flex flex-col gap-5 rounded-xl border border-line bg-surface p-5 sm:p-6"
    >
      <div>
        <Field
          label="What is it about?"
          required={open}
          maxLength={150}
          autoComplete="off"
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
        />
        <Fitting text={subject} />
      </div>
      {open ? (
        <div ref={rest} className="flex flex-col gap-4">
          {kind === "project" && <Trouble key={id} projectId={id} />}
          <TextArea
            label="What happened"
            hint="What did you do, what did you expect, and what came instead? A picture of the screen helps: you can paste it here. Write no passwords here."
            required
            rows={7}
            maxLength={20_000}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onPaste={added.paste}
          />
          <div className="grid items-start gap-4 sm:grid-cols-2">
            {places.length > 1 && (
              <SelectField
                label="For"
                value={at}
                onChange={(e) => {
                  const to = Number(e.target.value);
                  setAt(to);
                  setThing(first(places[to]));
                }}
              >
                {places.map((p, i) => (
                  <option key={p.customerId || p.projects[0]?.id} value={i}>
                    {p.customerId ? p.name : `The project ${p.name}`}
                  </option>
                ))}
              </SelectField>
            )}
            <SelectField
              label="What kind of question it is"
              value={topic}
              onChange={(e) => setTopic(Number(e.target.value))}
            >
              {topics.map((t) => (
                <option key={t} value={t}>
                  {topicLabels[t]}
                </option>
              ))}
            </SelectField>
            {!guest && (
              <SelectField
                label="Which of your things"
                value={thing}
                onChange={(e) => setThing(e.target.value)}
              >
                <option value="">None of them</option>
                <AllOf kind="project" label="Projects" things={place.projects} />
                <AllOf kind="domain" label="Domains" things={place.domains} />
                <AllOf kind="bill" label="Bills" things={place.bills} />
              </SelectField>
            )}
          </div>
          <div className="flex flex-wrap items-start gap-x-3 gap-y-3">
            <AddFiles added={added} />
            <Secret value={secret} onChange={setSecret} />
          </div>
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap items-center gap-3">
            <Button type="submit" size="md" variant="primary" busy={busy} disabled={!!added.coming}>
              Send
            </Button>
            <Button size="md" disabled={busy} onClick={() => setOpen(false)}>
              Cancel
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
          <Button type="submit" size="md" variant="primary">
            Ask {host || "your host"}
          </Button>
          <span className="text-sm text-fg-muted">They answer here, and by email.</span>
        </div>
      )}
    </form>
  );
}

/** What is chosen to begin with: the project, if there is one alone. */
function first(place: HelpPlace | undefined): string {
  const [one, ...more] = place?.projects ?? [];
  return one && more.length === 0 ? `project ${one.id}` : "";
}
