// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { Plus, Trash2 } from "lucide-react";
import { Button, buttonClasses, PrimaryButton } from "./Button.tsx";

const meta = {
  title: "Components/Button",
  component: Button,
  args: { children: "Save changes" },
} satisfies Meta<typeof Button>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Secondary: Story = {};

export const Variants: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <Button variant="primary">Save</Button>
      <Button variant="secondary">Cancel</Button>
      <Button variant="ghost">More</Button>
      <Button variant="danger">
        <Trash2 aria-hidden size={14} />
        Delete account
      </Button>
    </div>
  ),
};

export const Sizes: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <Button size="sm">Small</Button>
      <Button size="md">Medium</Button>
      <Button size="lg">Large</Button>
      <PrimaryButton>Form submit</PrimaryButton>
    </div>
  ),
};

export const WithIcon: Story = {
  args: {
    variant: "primary",
    children: (
      <>
        <Plus aria-hidden size={14} />
        Add a site
      </>
    ),
  },
};

export const Busy: Story = { args: { variant: "primary", busy: true, children: "Saving" } };

export const Disabled: Story = { args: { disabled: true } };

export const LinkAsButton: Story = {
  render: () => (
    <a href="#pricing" className={buttonClasses({ variant: "primary", size: "md" })}>
      See plans
    </a>
  ),
};
