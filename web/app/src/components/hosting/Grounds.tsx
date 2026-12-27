// SPDX-License-Identifier: AGPL-3.0-only

import {
  type SuspensionGrounds as Message,
  SuspensionFound,
  SuspensionGround,
} from "@innkeeper/api";
import { ChoiceGroup, Field, TextArea } from "@innkeeper/ui";
import type { ReactNode } from "react";

type Ground =
  | SuspensionGround.BROKEN_INTO
  | SuspensionGround.LAW
  | SuspensionGround.TERMS
  | SuspensionGround.OTHER;

type Found = SuspensionFound.REPORTED | SuspensionFound.LOOKED | SuspensionFound.PROGRAM;

/** Why the staff suspend a project (ADR-0052, decision 24). */
export interface Grounds {
  ground: Ground;
  basis: string;
  because: string;
  found: Found;
  forGood: boolean;
}

export const groundsFrom = (g?: Message): Grounds => ({
  ground: (g?.ground || SuspensionGround.OTHER) as Ground,
  basis: g?.basis ?? "",
  because: g?.because ?? "",
  found: (g?.found || SuspensionFound.LOOKED) as Found,
  forGood: g?.forGood ?? false,
});

/** Whether the EU wants the owners to hear of it, with the reasons. */
export const owed = (g: Grounds) =>
  g.ground === SuspensionGround.LAW || g.ground === SuspensionGround.TERMS;

export type GroundsProblems = { basis?: string; because?: string };

export function checkGrounds(g: Grounds): GroundsProblems {
  if (!owed(g)) return {};
  const law = g.ground === SuspensionGround.LAW;
  return {
    ...(g.basis.trim()
      ? {}
      : { basis: law ? "Say which law it is." : "Say which clause of your terms it is." }),
    ...(g.because.trim() ? {} : { because: "Say why that applies." }),
  };
}

const grounds: { value: Ground; label: string; hint?: string }[] = [
  {
    value: SuspensionGround.BROKEN_INTO,
    label: "Somebody broke into it",
    hint: "Such as a site that sends spam without its owner knowing.",
  },
  {
    value: SuspensionGround.LAW,
    label: "It is against the law",
    hint: "The EU wants its owners to be told which law, and why it applies.",
  },
  {
    value: SuspensionGround.TERMS,
    label: "It is against your terms",
    hint: "The EU wants its owners to be told which clause, and why it applies.",
  },
  { value: SuspensionGround.OTHER, label: "Something else" },
];

/** Asks for the kind of reason, and for the law and the terms, for all that has to be told. */
export function GroundsFields({
  name,
  value: g,
  problems,
  onChange,
  children,
}: {
  /** Makes the fields' names unique on a page with several. */
  name: string;
  value: Grounds;
  problems: GroundsProblems;
  onChange: (g: Grounds) => void;
  /** Asks what happened, which comes before why that is wrong. */
  children: ReactNode;
}) {
  const law = g.ground === SuspensionGround.LAW;
  return (
    <>
      <ChoiceGroup
        legend="What is wrong"
        name={`${name}-ground`}
        value={g.ground}
        onChange={(ground) => onChange({ ...g, ground })}
        choices={grounds}
      />
      {children}
      {owed(g) && (
        <>
          <Field
            label={law ? "Which law" : "Which clause of your terms"}
            hint={law ? "Such as § 263a StGB, computer fraud." : "Such as 5.2, no unwanted emails."}
            maxLength={300}
            error={problems.basis}
            value={g.basis}
            onChange={(e) => onChange({ ...g, basis: e.target.value })}
          />
          <TextArea
            label="Why it applies"
            rows={2}
            maxLength={2000}
            error={problems.because}
            value={g.because}
            onChange={(e) => onChange({ ...g, because: e.target.value })}
          />
          <ChoiceGroup
            legend="How you know of it"
            name={`${name}-found`}
            value={g.found}
            onChange={(found) => onChange({ ...g, found })}
            choices={[
              {
                value: SuspensionFound.REPORTED,
                label: "Somebody reported it",
                hint: "They do not read who.",
              },
              { value: SuspensionFound.LOOKED, label: "We saw it ourselves" },
              {
                value: SuspensionFound.PROGRAM,
                label: "A program found it",
                hint: "Such as the look for false pages.",
              },
            ]}
          />
          <ChoiceGroup
            legend="For how long"
            name={`${name}-long`}
            value={g.forGood ? "good" : "until"}
            onChange={(v) => onChange({ ...g, forGood: v === "good" })}
            choices={[
              { value: "until", label: "Until all is put right" },
              { value: "good", label: "For good", hint: "They have to ask you for their data." },
            ]}
          />
        </>
      )}
    </>
  );
}

const foundText: Record<SuspensionFound, string> = {
  [SuspensionFound.UNSPECIFIED]: "",
  [SuspensionFound.REPORTED]: "Somebody reported it.",
  [SuspensionFound.LOOKED]: "Nobody reported it: the host saw it.",
  [SuspensionFound.PROGRAM]: "A program found it, and a person decided.",
};

/** Which law or clause it is and why it applies, for whoever reads why a project is suspended. */
export function GroundsText({ grounds: g }: { grounds?: Message }) {
  if (g?.ground !== SuspensionGround.LAW && g?.ground !== SuspensionGround.TERMS) return null;
  return (
    <div className="mt-2 flex flex-col gap-1">
      <p className="break-words">
        {g.ground === SuspensionGround.LAW
          ? "It is against the law: "
          : "It is against the host’s terms: "}
        {g.basis}
      </p>
      <p className="whitespace-pre-line break-words">{g.because}</p>
      <p>
        {foundText[g.found]}{" "}
        {g.forGood ? "It is not meant to end." : "It ends once all is put right."}
      </p>
    </div>
  );
}
