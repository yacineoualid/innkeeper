// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Dialog, Field } from "@innkeeper/ui";
import { type ReactNode, useState } from "react";

/** From so many on, there is a field to look for one. */
const many = 8;

export interface Picked {
  key: string;
  title: string;
  /** What else tells it from the others, such as its language. */
  aside?: string;
  /** How it begins. */
  text?: string;
}

/** A small button that opens a list of what can be put into what somebody writes. */
export function Pick<T extends Picked>({
  icon,
  label,
  title,
  description,
  items,
  onPick,
}: {
  icon: ReactNode;
  label: string;
  title: string;
  description?: string;
  items: readonly T[];
  onPick: (item: T) => void;
}) {
  const [open, setOpen] = useState(false);
  const [words, setWords] = useState("");
  if (items.length === 0) return null;
  const look = words.trim().toLowerCase();
  const fit = items.filter(
    (i) => !look || `${i.title} ${i.text ?? ""}`.toLowerCase().includes(look),
  );
  return (
    <Dialog
      title={title}
      description={description}
      open={open}
      onOpenChange={(to) => {
        setOpen(to);
        setWords("");
      }}
      trigger={
        <Button variant="ghost" className="font-medium">
          {icon}
          {label}
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        {items.length >= many && (
          <Field
            label="Find one"
            type="search"
            autoComplete="off"
            value={words}
            onChange={(e) => setWords(e.target.value)}
          />
        )}
        {fit.length === 0 && <p className="text-fg-muted">None is like that.</p>}
        {fit.length > 0 && (
          <ul aria-label={title} className="-mx-2 flex flex-col gap-0.5">
            {fit.map((i) => (
              <li key={i.key}>
                <button
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    onPick(i);
                  }}
                  className="w-full rounded-md px-2 py-2.5 text-start hover:bg-track focus-visible:outline-2 focus-visible:outline-focus"
                >
                  <span className="font-semibold [overflow-wrap:anywhere]">{i.title}</span>
                  {i.aside && <span className="text-fg-muted">, {i.aside}</span>}
                  {i.text && (
                    <span className="mt-0.5 line-clamp-2 block [overflow-wrap:anywhere] text-fg-muted">
                      {i.text}
                    </span>
                  )}
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  );
}
