// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { ArrowRight, Mail, Smartphone } from "lucide-react";
import { useState } from "react";
import { Aside } from "./Aside.tsx";
import { Button } from "./Button.tsx";
import { type DayChoice, Days } from "./Days.tsx";
import { Badge } from "./Feedback.tsx";
import { Card } from "./Layout.tsx";
import {
  Checks,
  Columns,
  Facts,
  More,
  moreRow,
  Thing,
  Things,
  thingLink,
  Used,
} from "./Things.tsx";

const meta = {
  title: "Components/Things",
  component: Things,
  args: { label: "Mailboxes", children: null },
} satisfies Meta<typeof Things>;

export default meta;
type Story = StoryObj<typeof meta>;

const gb = (n: number) => `${n} GB`;

/** What one has, with what is said of each, and what one does with it most. */
export const Mailboxes: Story = {
  render: () => (
    <Things label="Email under example.com">
      <Thing
        icon={<Mail size={20} />}
        title={
          <a href="#hello" className={thingLink}>
            hello@example.com
          </a>
        }
        aside={<Used label="Room in hello@example.com" value={0.8} max={5} format={gb} />}
        actions={<Button>Read it</Button>}
        opens
      >
        Three phones and programs read it
      </Thing>
      <Thing
        icon={<ArrowRight size={20} />}
        quiet
        title={
          <a href="#info" className={thingLink}>
            info@example.com
          </a>
        }
        status={<Badge tone="success">Ready</Badge>}
        opens
      >
        Leads to hello
      </Thing>
    </Things>
  ),
};

/** With words in place of a small picture: beside the name if there is room for them, and else below it. */
export const People: Story = {
  render: () => (
    <Things label="Who gets in">
      {[
        ["AB", "Anna Berg", "anna@example.com", "Everything, and the bills", "That is you"],
        ["TB", "Tom Berg", "tom@example.com", "Everything, but not the bills", "Here yesterday"],
      ].map(([sign, name, email, may, last]) => (
        <Thing
          key={email}
          icon={<span className="text-sm font-semibold">{sign}</span>}
          quiet
          title={<span className="font-semibold">{name}</span>}
          words
          aside={
            <>
              <span className="font-medium">{may}</span>
              <span className="text-fg-muted">{last}</span>
            </>
          }
          actions={<Button aria-label={`Change ${name}`}>Change</Button>}
        >
          {email}
        </Thing>
      ))}
    </Things>
  ),
};

/** What was looked at. Each sign is said in words as well. */
export const WhatWasLookedAt: Story = {
  render: () => (
    <Checks
      label="How the mail is"
      checks={[
        { id: "mx", state: "good", title: "Its mail comes here" },
        {
          id: "fakes",
          state: "better",
          title: "Others could write in your name",
          children: "For 30 days, all real mail had your signature.",
          action: <Button>Have them refuse fakes</Button>,
        },
        { id: "spf", state: "bad", title: "Others take your mail for spam" },
        { id: "dkim", state: "unknown", title: "Your signature: the DNS gave no answer" },
      ]}
    />
  ),
};

/** The page's subject on the left, and on the right what belongs to it. */
export const TwoColumns: Story = {
  render: () => (
    <Columns
      beside={
        <Card title="Yours until 14 March 2027">
          <Facts
            facts={[
              ["Renews by itself", "€14.90 a year"],
              ["Registered with", "Example Registrar"],
            ]}
          />
        </Card>
      }
    >
      <Card title="What is under it">Each name, and where it leads.</Card>
    </Columns>
  ),
};

/** One of them, open at the side. On a phone it is a page of its own. */
export const OpenAtTheSide: Story = {
  render: function Render() {
    const [open, setOpen] = useState(true);
    return (
      <>
        <Button onClick={() => setOpen(true)}>hello@example.com</Button>
        <Aside
          title="hello@example.com"
          description="2,104 messages"
          open={open}
          onClose={() => setOpen(false)}
        >
          <Button variant="primary">Read it in the browser</Button>
          <button type="button" className={moreRow} aria-expanded={false}>
            <More icon={<Smartphone size={20} />} title="Let another phone in">
              Each has a password of its own
            </More>
          </button>
        </Aside>
      </>
    );
  },
};

const days: DayChoice[] = ["Today", "Yesterday", "Tue", "Mon", "Sun", "Sat", "Fri"].map(
  (top, i) => ({
    id: `d${i}`,
    top,
    day: 31 - i,
    bottom: "Dec",
    label: `${top}, ${31 - i} December, 02:14`,
  }),
);

/** Days, one of which is chosen, such as those of which there are backups. The row scrolls where it has no room. */
export const WhichDay: Story = {
  render: function WhichDay() {
    const [day, setDay] = useState("d1");
    return <Days legend="Which day" name="story" days={days} value={day} onChange={setDay} />;
  },
};
