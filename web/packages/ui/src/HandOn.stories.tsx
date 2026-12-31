// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { CopyButton, QrCode, ShownOnce } from "./index.ts";

export default { title: "Components/Handing on" } satisfies Meta;

export const Password: StoryObj = {
  render: () => (
    <div className="max-w-md">
      <ShownOnce label="Its password" value="kwm4t-8rzh2-vn9qp-d6xre">
        You see it only now. Later, each phone and each program can get one of its own.
      </ShownOnce>
    </div>
  ),
};

export const ForThePhone: StoryObj = {
  render: () => (
    <div className="flex max-w-md flex-wrap items-center gap-5">
      <QrCode
        value="https://autoconfig.annas-tulips.example/"
        label="A code for the camera of a phone. It leads to autoconfig.annas-tulips.example"
      />
      <p className="flex-[1_1_12rem]">Point the phone’s camera at it.</p>
    </div>
  ),
};

export const AllOfIt: StoryObj = {
  render: () => (
    <CopyButton variant="primary" size="md" value="lea@annas-tulips.example">
      Copy all of it, to hand it on
    </CopyButton>
  ),
};
