// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { Button } from "./Button.tsx";
import { PaperSheet } from "./PaperSheet.tsx";
import { Rule, Rules } from "./Rules.tsx";
import { Timeline, type TimelineStep } from "./Timeline.tsx";

const meta = {
  title: "Components/Money",
  component: Timeline,
  args: { label: "What happens with it", steps: [] },
} satisfies Meta<typeof Timeline>;

export default meta;
type Story = StoryObj<typeof meta>;

const steps: TimelineStep[] = [
  { id: "sent", state: "done", title: "Sent", children: "12 December, to tom@example.com" },
  { id: "first", state: "done", title: "The first letter went out", children: "30 December" },
  { id: "second", state: "next", title: "The second letter", children: "On 3 January" },
  { id: "still", state: "later", title: "The project stands still", children: "On 20 January" },
  { id: "ends", state: "later", title: "The contract ends", children: "On 21 March" },
];

/** What comes of something that nobody has to do: one below the other, beside what it is about. */
export const WhatHappens: Story = { args: { steps } };

/** The same across a list, where each row has one. Below each other on a phone. */
export const Across: Story = { args: { steps, across: true } };

/** A bill, as its customer gets it. It stays white in the dark. */
export const Paper: Story = {
  render: () => (
    <PaperSheet label="The bill N-2026-1190">
      <div className="flex justify-between gap-4">
        <p className="text-lg font-semibold">Nordlicht Hosting</p>
        <p className="text-end">
          <span className="block text-xl font-semibold">Bill</span>
          <span className="text-fg-muted">N-2026-1190</span>
        </p>
      </div>
      <p>To Harbour Books Ltd</p>
    </PaperSheet>
  ),
};

/** What was set up once. */
export const SetUpOnce: Story = {
  render: () => (
    <Rules label="Taxes">
      <Rule
        name="At home"
        holds="You charge 19% VAT in Germany"
        action={<Button aria-label="Change: At home">Change</Button>}
      >
        You are registered with the tax office there
      </Rule>
      <Rule name="Other countries" holds="None" action={<Button>Add one</Button>} />
    </Rules>
  ),
};
