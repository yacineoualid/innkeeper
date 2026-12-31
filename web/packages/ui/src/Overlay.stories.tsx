// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { ChevronDown, Copy, Pencil, Trash2 } from "lucide-react";
import { useState } from "react";
import { Button } from "./Button.tsx";
import { Dialog, DialogClose } from "./Dialog.tsx";
import {
  Menu,
  MenuItem,
  MenuLabel,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
} from "./Menu.tsx";
import { Sheet } from "./Sheet.tsx";

const meta = {
  title: "Components/Dialog and menu",
  component: Dialog,
  args: { title: "Delete shop.example.com?" },
} satisfies Meta<typeof Dialog>;

export default meta;
type Story = StoryObj<typeof meta>;

export const ConfirmDialog: Story = {
  render: () => (
    <Dialog
      title="Delete shop.example.com?"
      description="Its files, databases and email go with it. This cannot be undone."
      trigger={<Button variant="danger">Delete site</Button>}
      footer={
        <>
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <Button variant="danger">Delete site</Button>
        </>
      }
    />
  ),
};

export const OpenDialog: Story = {
  render: function Render() {
    const [open, setOpen] = useState(true);
    return (
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title="Pay invoice INV-1042"
        description="€12.00, due on 16 December."
        footer={
          <>
            <DialogClose asChild>
              <Button>Not now</Button>
            </DialogClose>
            <Button variant="primary">Pay with Visa ending 4242</Button>
          </>
        }
      />
    );
  },
};

export const ActionsMenu: Story = {
  render: () => (
    <Menu
      trigger={
        <Button>
          Actions
          <ChevronDown aria-hidden size={14} />
        </Button>
      }
    >
      <MenuItem icon={<Pencil size={14} />}>Rename</MenuItem>
      <MenuItem icon={<Copy size={14} />}>Clone to staging</MenuItem>
      <MenuSeparator />
      <MenuItem icon={<Trash2 size={14} />} danger>
        Delete
      </MenuItem>
    </Menu>
  ),
};

export const SwitcherMenu: Story = {
  render: function Render() {
    const [service, setService] = useState("pro");
    return (
      <Menu
        trigger={
          <Button>
            {service === "pro" ? "Pro hosting" : "Starter hosting"}
            <ChevronDown aria-hidden size={14} />
          </Button>
        }
      >
        <MenuLabel>Your services</MenuLabel>
        <MenuRadioGroup value={service} onChange={setService}>
          <MenuRadioItem value="pro" hint="example.com and 3 more">
            Pro hosting
          </MenuRadioItem>
          <MenuRadioItem value="starter" hint="blog.example.org">
            Starter hosting
          </MenuRadioItem>
        </MenuRadioGroup>
      </Menu>
    );
  },
};

/** For a phone: what has no room on the page comes up from below. */
export const OpenSheet: Story = {
  render: function Render() {
    const [open, setOpen] = useState(true);
    return (
      <Sheet title="More" open={open} onOpenChange={setOpen} trigger={<Button>More</Button>}>
        <ul className="px-3 pb-2">
          {["Domains", "Files and access", "Backups", "Security"].map((name) => (
            <li key={name} className="py-2.5 text-sm font-medium">
              {name}
            </li>
          ))}
        </ul>
      </Sheet>
    );
  },
};
