// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { AppWindow, BookOpen, Mail, Plus, Users } from "lucide-react";
import { useState } from "react";
import { Finder, FinderField, type FinderGroup } from "./Finder.tsx";

const meta = {
  title: "Components/Find or do",
  component: FinderField,
  args: { label: "Find or do", shortcut: "Ctrl K", onOpen: () => {} },
} satisfies Meta<typeof FinderField>;

export default meta;
type Story = StoryObj<typeof meta>;

const found: FinderGroup[] = [
  {
    label: "Do",
    items: [
      {
        id: "add",
        label: "Add a mailbox",
        icon: <Plus />,
        hint: "annas-tulips.example",
        marks: [[6, 10]],
      },
    ],
  },
  {
    label: "Go to",
    items: [
      { id: "page", label: "Email", icon: <Mail />, hint: "page", href: "#email", marks: [[1, 5]] },
      {
        id: "orders",
        label: "orders@annas-tulips.example",
        icon: <Mail />,
        hint: "mailbox, 1.4 of 5 GB",
        href: "#orders",
        into: "What you can do with orders@annas-tulips.example",
      },
      {
        id: "shop",
        label: "shop",
        icon: <AppWindow />,
        hint: "does not work",
        tone: "danger",
        href: "#shop",
        into: "What you can do with shop",
      },
    ],
  },
  {
    label: "Read",
    items: [
      { id: "help", label: "An email does not arrive", icon: <BookOpen />, hint: "help page" },
    ],
  },
];

/** What stands in the menu, and opens it. */
export const Field: Story = {
  render: (args) => (
    <div className="w-60 bg-side p-4">
      <FinderField {...args} />
    </div>
  ),
};

export const Open: Story = {
  render: function Render() {
    const [open, setOpen] = useState(true);
    const [words, setWords] = useState("mail");
    const [inside, setInside] = useState<string>();
    return (
      <>
        <FinderField label="Find or do" shortcut="Ctrl K" onOpen={() => setOpen(true)} />
        <Finder
          open={open}
          onOpenChange={setOpen}
          title="What do you want to find or do?"
          placeholder={inside ? "What about it?" : "Find something, or say what you want to do"}
          words={words}
          onWords={setWords}
          inside={inside}
          onLeave={() => setInside(undefined)}
          groups={found}
          said="5 results"
          onChoose={() => setOpen(false)}
          onInto={(i) => {
            setInside(i.label);
            setWords("");
          }}
        />
      </>
    );
  },
};

/** Within one thing: what can be done with it. */
export const Inside: Story = {
  render: () => (
    <Finder
      open
      onOpenChange={() => {}}
      title="What do you want to find or do?"
      placeholder="What about them?"
      words=""
      onWords={() => {}}
      inside="Annas Tulips"
      groups={[
        {
          label: "Do",
          items: [{ id: "write", label: "Write to them", icon: <Users />, hint: "a ticket" }],
        },
      ]}
      said="1 result"
      onChoose={() => {}}
    />
  ),
};
