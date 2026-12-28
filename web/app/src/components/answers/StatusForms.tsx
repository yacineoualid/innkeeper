// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type DeskEntry,
  type ReadStatusDeskResponse,
  StatusEditorService,
  type StatusPart,
  StatusState,
} from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useState } from "react";
import { pageLanguages } from "../../lib/answers.ts";
import { fromField, toField } from "../../lib/localTime.ts";
import { statusParts } from "../../lib/statusPage.ts";
import { useAction } from "../domains/useAction.ts";

interface FormProps {
  desk: ReadStatusDeskResponse;
  /** The one that is changed. */
  entry?: DeskEntry;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}

/** What something is about: a server, and what of it. */
function useAbout({ desk, entry: d }: Pick<FormProps, "desk" | "entry">) {
  const [server, setServer] = useState(d?.entry?.serverId ?? desk.servers[0]?.id ?? "");
  const [chosen, setChosen] = useState<StatusPart[]>(d?.entry?.parts ?? []);
  const has = [
    ...(server
      ? (desk.servers.find((s) => s.id === server)?.parts ?? [])
      : desk.servers.flatMap((s) => s.parts)),
    ...desk.common,
  ];
  const parts = chosen.filter((p) => has.includes(p));
  const fields = (legend: string) => (
    <>
      {(desk.servers.length > 1 || (d && !d.entry?.serverId)) && (
        <SelectField label="Where" value={server} onChange={(e) => setServer(e.target.value)}>
          {desk.servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.hostName}
              {s.shownAs && ` (${s.shownAs})`}
            </option>
          ))}
          <option value="">On all servers</option>
        </SelectField>
      )}
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-2 text-sm font-medium">{legend}</legend>
        {statusParts
          .filter(([p]) => has.includes(p))
          .map(([p, name]) => (
            <Checkbox
              key={p}
              label={name}
              checked={parts.includes(p)}
              onChange={(e) =>
                setChosen(e.target.checked ? [...parts, p] : parts.filter((x) => x !== p))
              }
            />
          ))}
      </fieldset>
    </>
  );
  return { serverId: server, parts, fields };
}

/** A text in both languages, of which one can be empty. */
function useTexts(first: Record<string, string> = {}) {
  const [texts, setTexts] = useState(first);
  const fields = (label: string, required: boolean) => (
    <div className="grid items-start gap-4 sm:grid-cols-2">
      {Object.entries(pageLanguages).map(([l, name]) => (
        <TextArea
          key={l}
          label={`${label} in ${name}`}
          rows={3}
          maxLength={5000}
          required={required && !Object.values(texts).some((t) => t.trim())}
          value={texts[l] ?? ""}
          onChange={(e) => setTexts((all) => ({ ...all, [l]: e.target.value }))}
        />
      ))}
    </div>
  );
  return {
    texts: Object.entries(texts)
      .filter(([, text]) => text.trim())
      .map(([language, text]) => ({ language, text })),
    fields,
  };
}

function Frame({
  title,
  save,
  disabled,
  action,
  onSave,
  onCancel,
  children,
}: {
  title: string;
  save: string;
  disabled?: boolean;
  action: ReturnType<typeof useAction>;
  onSave: () => void;
  onCancel: () => void;
  children: ReactNode;
}) {
  return (
    <form
      aria-label={title}
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        onSave();
      }}
      className="flex flex-col gap-5 rounded-lg border border-line bg-canvas p-4 text-sm"
    >
      <p className="font-medium">{title}</p>
      {children}
      {action.error && <Notice tone="danger">{action.error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={action.busy !== ""} disabled={disabled}>
          {save}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}

/** Something is wrong that Innkeeper did not find, or it is about something else. */
export function FaultForm({ desk, entry: d, onDone, onCancel }: FormProps) {
  const client = createClient(StatusEditorService, useTransport());
  const about = useAbout({ desk, entry: d });
  const words = useTexts();
  const [state, setState] = useState(d?.entry?.state ?? StatusState.TROUBLE);
  const [began, setBegan] = useState(toField(d?.entry?.beganAt));
  const action = useAction(onDone);
  const same = d?.entry?.beganAt && began === toField(d.entry.beganAt);
  return (
    <Frame
      title={d ? "Change a fault" : "Something is wrong"}
      save={d ? "Save" : "Put it on the page"}
      disabled={about.parts.length === 0}
      action={action}
      onCancel={onCancel}
      onSave={() =>
        void action.run("save", () =>
          client.saveFault({
            id: d?.entry?.id ?? "",
            serverId: about.serverId,
            parts: about.parts,
            state,
            beganAt: same ? undefined : fromField(began),
            texts: words.texts,
          }),
        )
      }
    >
      {about.fields("What does not work")}
      <ChoiceGroup
        legend="How bad it is"
        name="state"
        layout="grid"
        value={state}
        onChange={setState}
        choices={[
          { value: StatusState.TROUBLE, label: "It has trouble", hint: "Slow, or not always." },
          { value: StatusState.AWAY, label: "It is away", hint: "Nothing works." },
        ]}
      />
      <Field
        label="Since when"
        type="datetime-local"
        hint={d ? undefined : "Empty: since now."}
        className="sm:max-w-80"
        value={began}
        onChange={(e) => setBegan(e.target.value)}
      />
      {!d && words.fields("What you know", false)}
    </Frame>
  );
}

/** Work that is planned. */
export function WorkForm({ desk, entry: d, onDone, onCancel }: FormProps) {
  const client = createClient(StatusEditorService, useTransport());
  const about = useAbout({ desk, entry: d });
  const words = useTexts(
    Object.fromEntries(d?.entry?.words[0]?.texts.map((t) => [t.language, t.text]) ?? []),
  );
  const [begins, setBegins] = useState(toField(d?.entry?.beganAt));
  const [ends, setEnds] = useState(toField(d?.entry?.endsAt));
  const [email, setEmail] = useState(d ? d.email : desk.emails);
  const [again, setAgain] = useState(true);
  const action = useAction(onDone);
  const sent = !!d?.emailedAt;
  return (
    <Frame
      title={d ? "Change planned work" : "Plan work"}
      save="Save"
      disabled={about.parts.length === 0}
      action={action}
      onCancel={onCancel}
      onSave={() =>
        void action.run("save", () =>
          client.saveWork({
            id: d?.entry?.id ?? "",
            serverId: about.serverId,
            parts: about.parts,
            beginsAt: fromField(begins),
            endsAt: fromField(ends),
            texts: words.texts,
            email: sent || email,
            again: sent && again,
          }),
        )
      }
    >
      {about.fields("What may not work meanwhile")}
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <Field
          label="From"
          type="datetime-local"
          required
          value={begins}
          onChange={(e) => setBegins(e.target.value)}
        />
        <Field
          label="Until"
          type="datetime-local"
          required
          value={ends}
          onChange={(e) => setEnds(e.target.value)}
        />
      </div>
      {words.fields("What you do, and what one notices", true)}
      <p className="text-fg-muted">
        It stands on the page a week before. What fails meanwhile is part of it.
      </p>
      {sent ? (
        <Checkbox
          label="Send them a new letter"
          hint="They have one already. Send another one if the time or something else is different now."
          checked={again}
          onChange={(e) => setAgain(e.target.checked)}
        />
      ) : (
        <Checkbox
          label="Tell the customers there by email"
          hint={
            desk.emails
              ? "Their owners get a letter, a week before at the earliest."
              : "There is no relay for emails. You enter one in the settings."
          }
          disabled={!desk.emails}
          checked={email && desk.emails}
          onChange={(e) => setEmail(e.target.checked)}
        />
      )}
    </Frame>
  );
}

/** Adds words to something that is there. */
export function SayForm({
  id,
  about,
  canEnd,
  onDone,
  onCancel,
}: {
  id: string;
  about: string;
  /** Whether it goes on, and can be said to be over. */
  canEnd: boolean;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(StatusEditorService, useTransport());
  const words = useTexts();
  const [over, setOver] = useState(false);
  const action = useAction(onDone);
  return (
    <Frame
      title={`Say something about ${about}`}
      save="Put it on the page"
      action={action}
      onCancel={onCancel}
      onSave={() =>
        void action.run("say", () => client.sayOnStatus({ id, texts: words.texts, over }))
      }
    >
      {words.fields("What you know", !over)}
      {canEnd && (
        <Checkbox label="It is over" checked={over} onChange={(e) => setOver(e.target.checked)} />
      )}
    </Frame>
  );
}
