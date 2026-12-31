// SPDX-License-Identifier: Apache-2.0

import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { Button, PrimaryButton } from "./Button.tsx";
import { ColumnChart, LineChart } from "./Chart.tsx";
import { Dialog, DialogClose } from "./Dialog.tsx";
import { Notice } from "./Feedback.tsx";
import { Checkbox, ChoiceGroup, Field, SegmentedControl, Switch, TextArea } from "./Form.tsx";
import { Meter } from "./Layout.tsx";
import { Menu, MenuItem, MenuRadioGroup, MenuRadioItem } from "./Menu.tsx";
import { Door, initials, NeedsLater, NeedsYou, NothingNeeded } from "./Page.tsx";
import { Sheet } from "./Sheet.tsx";

describe("Button", () => {
  it("is disabled and busy while busy", () => {
    render(<Button busy>Save</Button>);
    const button = screen.getByRole("button", { name: "Save" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button).toHaveAttribute("type", "button");
  });

  it("submits a form as the primary button", () => {
    render(<PrimaryButton>Continue</PrimaryButton>);
    expect(screen.getByRole("button", { name: "Continue" })).toHaveAttribute("type", "submit");
  });
});

describe("Field", () => {
  it("links the hint and the error, and marks the input invalid", () => {
    render(<Field label="Email" hint="For receipts." error="Enter an email address." />);
    const input = screen.getByLabelText("Email");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveAccessibleDescription("For receipts. Enter an email address.");
  });

  it("is valid without an error", () => {
    render(<Field label="Email" />);
    expect(screen.getByLabelText("Email")).not.toHaveAttribute("aria-invalid");
  });

  it("keeps a given id, so an error summary can link to it", () => {
    render(<Field id="email" label="Email" error="Enter an email address." />);
    const input = screen.getByLabelText("Email");
    expect(input).toHaveAttribute("id", "email");
    expect(input).toHaveAccessibleDescription("Enter an email address.");
  });
});

describe("TextArea", () => {
  it("keeps its border when it gets a class", () => {
    render(<TextArea label="Public key" className="font-mono" />);
    expect(screen.getByLabelText("Public key")).toHaveClass("font-mono", "border");
  });
});

describe("Checkbox", () => {
  it("links its error and marks itself invalid", () => {
    render(<Checkbox label="I accept the terms" error="Accept the terms to continue." />);
    const box = screen.getByRole("checkbox", { name: "I accept the terms" });
    expect(box).toHaveAttribute("aria-invalid", "true");
    expect(box).toHaveAccessibleDescription("Accept the terms to continue.");
  });
});

describe("ChoiceGroup", () => {
  it("reports the chosen value and skips disabled choices", () => {
    const onChange = vi.fn();
    render(
      <ChoiceGroup
        legend="Plan"
        name="plan"
        value="a"
        onChange={onChange}
        choices={[
          { value: "a", label: "Starter", hint: "1 site" },
          { value: "b", label: "Pro", aside: "€9/mo" },
          { value: "c", label: "Agency", disabled: true },
        ]}
      />,
    );
    expect(screen.getByRole("group", { name: "Plan" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Starter" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Starter" })).toHaveAccessibleDescription("1 site");
    fireEvent.click(screen.getByRole("radio", { name: "Pro" }));
    expect(onChange).toHaveBeenCalledWith("b");
    expect(screen.getByRole("radio", { name: "Agency" })).toBeDisabled();
  });
});

describe("SegmentedControl", () => {
  it("is a group of radios named by its legend", () => {
    const onChange = vi.fn();
    render(
      <SegmentedControl
        legend="Billing period"
        hideLegend
        name="period"
        value="monthly"
        onChange={onChange}
        options={[
          { value: "monthly", label: "Monthly" },
          { value: "yearly", label: "Yearly" },
        ]}
      />,
    );
    expect(screen.getByRole("group", { name: "Billing period" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Monthly" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "Yearly" }));
    expect(onChange).toHaveBeenCalledWith("yearly");
  });
});

function SwitchHarness() {
  const [on, setOn] = useState(false);
  return (
    <Switch
      label="Automatic renewal"
      hint="At the end of each period."
      checked={on}
      onChange={setOn}
    />
  );
}

describe("Switch", () => {
  it("toggles and says whether it is on", () => {
    render(<SwitchHarness />);
    const sw = screen.getByRole("switch", { name: "Automatic renewal" });
    expect(sw).toHaveAttribute("aria-checked", "false");
    expect(sw).toHaveAccessibleDescription("At the end of each period.");
    fireEvent.click(sw);
    expect(sw).toHaveAttribute("aria-checked", "true");
  });
});

describe("Meter", () => {
  it("writes out the values and exposes them as a meter", () => {
    render(<Meter label="Disk space" value={45} max={50} format={(v) => `${v} GB`} />);
    const meter = screen.getByRole("meter", { name: "Disk space" });
    expect(meter).toHaveAttribute("aria-valuenow", "45");
    expect(meter).toHaveAttribute("aria-valuemax", "50");
    expect(meter).toHaveAttribute("aria-valuetext", "45 GB of 50 GB");
    expect(screen.getByText("45 GB of 50 GB")).toHaveClass("font-medium", "text-fg");
    expect(meter.firstElementChild).toHaveClass("bg-lamp");
  });

  it("turns red near the limit and caps the bar at the maximum", () => {
    render(<Meter label="Mailboxes" value={12} max={10} />);
    expect(screen.getByRole("meter")).toHaveAttribute("aria-valuenow", "10");
    expect(screen.getByText("12 of 10")).toHaveClass("text-danger-fg");
  });

  it("shows only the value when the allowance is unlimited", () => {
    render(<Meter label="Databases" value={3} />);
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
    expect(screen.getByText("3, unlimited")).toBeInTheDocument();
  });
});

describe("NeedsYou", () => {
  it("is a list with what settles each, and nothing at all with nothing to do", () => {
    const { container, rerender } = render(
      <NeedsYou
        needs={[
          { id: "a", title: "A bill is late", action: <button type="button">Pay</button> },
          {
            id: "b",
            title: "A site is down",
            children: "Since 08:31.",
            action: <a href="#b">Look</a>,
          },
        ]}
      />,
    );
    const list = within(screen.getByRole("region", { name: "Needs you" }));
    expect(list.getAllByRole("listitem")).toHaveLength(2);
    expect(list.getByRole("button", { name: "Pay" })).toBeInTheDocument();
    rerender(<NeedsYou needs={[]} more={<a href="#all">More</a>} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("says where the others are", () => {
    render(<NeedsYou needs={[{ id: "a", title: "A bill is late" }]} more="Five more" />);
    expect(screen.getByRole("region", { name: "Needs you" })).toHaveTextContent("Five more");
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("NeedsLater", () => {
  it("is a list, and nothing at all with nothing in it", () => {
    const { container, rerender } = render(
      <NeedsLater
        label="Today"
        needs={[{ id: "a", title: "A bill is late", when: "Since 08:31" }]}
      />,
    );
    expect(screen.getByRole("list", { name: "Today" })).toHaveTextContent("Since 08:31");
    rerender(<NeedsLater label="Today" needs={[]} />);
    expect(container).toBeEmptyDOMElement();
  });
});

describe("NothingNeeded", () => {
  it("says so where the lamp would be", () => {
    render(<NothingNeeded>All is well.</NothingNeeded>);
    const here = screen.getByRole("region", { name: "Needs you" });
    expect(here).toHaveTextContent("Nothing needs you");
    expect(here).toHaveTextContent("All is well.");
  });
});

describe("Door", () => {
  it("has the first letters of a name, and leaves the name itself to the words beside it", () => {
    const names = ["Annas Tulips", "Café Lumen", "  (the) old inn ", "émile", "42", "→"];
    expect(names.map(initials)).toEqual(["AT", "CL", "TO", "É", "4", ""]);
    const { container } = render(<Door name="Annas Tulips" />);
    expect(container.firstElementChild).toHaveAttribute("aria-hidden", "true");
  });
});

describe("Notice", () => {
  it("announces errors at once and other messages politely", () => {
    render(
      <>
        <Notice tone="danger">Failed.</Notice>
        <Notice tone="success" title="Paid">
          Thank you.
        </Notice>
      </>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Failed.");
    expect(screen.getByRole("status")).toHaveTextContent("PaidThank you.");
  });
});

describe("Sheet", () => {
  it("opens from its trigger, closes with Escape and returns focus", async () => {
    render(
      <Sheet title="More" trigger={<Button>Open the menu</Button>}>
        <a href="/backups">Backups</a>
      </Sheet>,
    );
    const trigger = screen.getByRole("button", { name: "Open the menu" });
    trigger.focus();
    fireEvent.click(trigger);
    const sheet = await screen.findByRole("dialog", { name: "More" });
    expect(screen.getByRole("link", { name: "Backups" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
    fireEvent.keyDown(sheet, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(trigger).toHaveFocus());
  });
});

describe("Dialog", () => {
  it("opens from its trigger, closes with Escape and returns focus", async () => {
    render(
      <Dialog
        title="Delete site?"
        description="This cannot be undone."
        trigger={<Button>Delete</Button>}
        footer={
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
        }
      />,
    );
    const trigger = screen.getByRole("button", { name: "Delete" });
    trigger.focus();
    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog", { name: "Delete site?" });
    expect(dialog).toHaveAccessibleDescription("This cannot be undone.");
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("closes from a DialogClose button", async () => {
    render(
      <Dialog
        title="Pay invoice"
        trigger={<Button>Pay</Button>}
        footer={
          <DialogClose asChild>
            <Button>Not now</Button>
          </DialogClose>
        }
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Pay" }));
    fireEvent.click(await screen.findByRole("button", { name: "Not now" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("Menu", () => {
  it("opens from the keyboard and runs the chosen item", async () => {
    const onSelect = vi.fn();
    render(
      <Menu trigger={<Button>Actions</Button>}>
        <MenuItem onSelect={onSelect}>Rename</MenuItem>
        <MenuItem danger>Delete</MenuItem>
      </Menu>,
    );
    const trigger = screen.getByRole("button", { name: "Actions" });
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "Enter" });
    const item = await screen.findByRole("menuitem", { name: "Rename" });
    await act(async () => {
      fireEvent.click(item);
    });
    expect(onSelect).toHaveBeenCalledOnce();
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("chooses one item of a radio group", async () => {
    const onChange = vi.fn();
    render(
      <Menu trigger={<Button>Pro hosting</Button>}>
        <MenuRadioGroup value="pro" onChange={onChange}>
          <MenuRadioItem value="pro">Pro hosting</MenuRadioItem>
          <MenuRadioItem value="starter">Starter hosting</MenuRadioItem>
        </MenuRadioGroup>
      </Menu>,
    );
    const trigger = screen.getByRole("button", { name: "Pro hosting" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "Enter" });
    expect(await screen.findByRole("menu", { name: "Pro hosting" })).toBeInTheDocument();
    expect(screen.getByRole("menuitemradio", { name: "Pro hosting" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    await act(async () => {
      fireEvent.click(screen.getByRole("menuitemradio", { name: "Starter hosting" }));
    });
    expect(onChange).toHaveBeenCalledWith("starter");
  });
});

describe("ColumnChart", () => {
  const chart = (values: (number | undefined)[]) => (
    <ColumnChart
      title="Billed"
      head="Month"
      name="Without tax"
      columns={values.map((value, i) => ({ label: `Month ${i + 1}`, short: `${i + 1}`, value }))}
      format={(v) => `€${v}`}
    />
  );

  it("tells each value to people who use the keyboard", () => {
    render(chart([10, undefined, 0]));
    const slider = screen.getByRole("slider", { name: "Billed, one after the other" });
    expect(slider).toHaveAttribute("aria-valuetext", "None chosen");
    act(() => slider.focus());
    expect(slider).toHaveAttribute("aria-valuetext", "Month 3: €0");
    fireEvent.change(slider, { target: { value: "1" } });
    expect(slider).toHaveAttribute("aria-valuetext", "Month 2: –");
    fireEvent.change(slider, { target: { value: "0" } });
    expect(slider).toHaveAttribute("aria-valuetext", "Month 1: €10");
  });

  it("has a column only for what there is, and all of it in a table", () => {
    const { container } = render(chart([10, undefined, 0, 5]));
    const drawn = [...container.querySelectorAll("path.fill-chart-1")];
    expect(drawn).toHaveLength(2);
    // 10 is as high as the axis, and 5 is half of that: from 128 up to 10, and up to 69.
    expect(drawn[0]?.getAttribute("d")).toMatch(/,128\.0V14\.0q/);
    expect(drawn[1]?.getAttribute("d")).toMatch(/,128\.0V73\.0q/);
    const details = screen.getByText("As a table").closest("details") as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event("toggle"));
    const rows = within(screen.getByRole("table", { name: "Billed" })).getAllByRole("row");
    expect(rows.map((r) => r.textContent)).toEqual([
      "MonthWithout tax",
      "Month 1€10",
      "Month 2–",
      "Month 3€0",
      "Month 4€5",
    ]);
  });

  it("says so if nothing is known", () => {
    render(chart([undefined, undefined]));
    expect(screen.getByText("There is nothing to show yet.")).toBeVisible();
    expect(screen.queryByRole("slider")).toBeNull();
  });
});

describe("LineChart", () => {
  const minute = 60_000;
  const from = new Date(2026, 11, 24, 10, 0).getTime();
  const chart = (values: (number | undefined)[]) => (
    <LineChart
      title="Memory"
      series={[{ name: "In use" }, { name: "Swap" }]}
      points={values.map((v, i) => ({ at: from + i * minute, values: [v, 1] }))}
      from={from}
      until={from + 60 * minute}
      step={minute}
      format={(v) => `${v} MiB`}
      limit={{ name: "Allowance", value: 50 }}
    />
  );

  it("tells a moment's values to people who use the keyboard", () => {
    render(chart([10, 20, undefined]));
    const slider = screen.getByRole("slider", { name: "Memory, moment by moment" });
    expect(slider).toHaveAttribute("aria-valuetext", "No moment chosen");
    act(() => slider.focus());
    expect(slider.getAttribute("aria-valuetext")).toMatch(/02.*: In use –, Swap 1 MiB$/);
    fireEvent.change(slider, { target: { value: "0" } });
    expect(slider.getAttribute("aria-valuetext")).toMatch(/00.*: In use 10 MiB, Swap 1 MiB$/);
  });

  it("has all values in a table, newest first", () => {
    render(chart([10, 20]));
    expect(screen.queryByRole("table")).toBeNull();
    const details = screen.getByText("As a table").closest("details") as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event("toggle"));
    const rows = within(screen.getByRole("table")).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(rows[1]).toHaveTextContent("20 MiB");
    expect(screen.getByRole("table", { name: "Memory. Allowance: 50 MiB" })).toBeVisible();
  });

  it("leaves a gap where nothing was measured, and shows a point alone", () => {
    const { container } = render(chart([10, undefined, undefined, 20, 30, undefined, 40]));
    const line = container.querySelector("path.stroke-chart-1")?.getAttribute("d") ?? "";
    expect(line.match(/M/g)).toHaveLength(3);
    expect(line.match(/h0\.01/g)).toHaveLength(2);
  });

  it("fits its column at once when the first values come later", () => {
    const width = vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(300);
    const { container, rerender } = render(chart([]));
    rerender(chart([10, 20]));
    const ends = [...container.querySelectorAll("line")].map((l) => Number(l.getAttribute("x2")));
    expect(ends.length).toBeGreaterThan(0);
    expect(Math.max(...ends)).toBeLessThanOrEqual(300);
    width.mockRestore();
  });

  it("says so when there is nothing", () => {
    render(chart([]));
    expect(screen.getByText("Nothing was measured in this time.")).toBeVisible();
    expect(screen.queryByRole("slider")).toBeNull();
  });
});
