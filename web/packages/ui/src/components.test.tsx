// SPDX-License-Identifier: Apache-2.0

import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { Aside } from "./Aside.tsx";
import { Button, PrimaryButton } from "./Button.tsx";
import { ColumnChart, LineChart } from "./Chart.tsx";
import { Days } from "./Days.tsx";
import { Dialog, DialogClose } from "./Dialog.tsx";
import { Notice } from "./Feedback.tsx";
import { Finder, type FinderGroup } from "./Finder.tsx";
import { Checkbox, ChoiceGroup, Field, SegmentedControl, Switch, TextArea } from "./Form.tsx";
import { ShownOnce } from "./HandOn.tsx";
import { Kept } from "./Kept.tsx";
import { Meter } from "./Layout.tsx";
import { Menu, MenuItem, MenuRadioGroup, MenuRadioItem } from "./Menu.tsx";
import { Door, initials, NeedsLater, NeedsYou, NothingNeeded } from "./Page.tsx";
import { Sheet } from "./Sheet.tsx";
import { Checks, Thing, Things, thingLink, Used } from "./Things.tsx";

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

describe("Dialog that keeps", () => {
  it("stays when somebody clicks beside it, and closes with Escape", async () => {
    const said: boolean[] = [];
    render(<Dialog open keep title="Its password" onOpenChange={(to) => said.push(to)} />);
    // Radix listens from the next moment on.
    await act(() => new Promise((done) => setTimeout(done, 1)));
    fireEvent.pointerDown(document.body);
    fireEvent.click(document.body);
    expect(said).toEqual([]);
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    expect(said).toEqual([false]);
  });
});

function PageWithWindow({ gone = false }: { gone?: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Add
      </button>
      {(gone ? open : true) && <Dialog open={open} onOpenChange={setOpen} title="A window" />}
    </>
  );
}

function Section({ seen }: { seen: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <Kept seen={seen}>
      <input aria-label="Half typed" />
      <Dialog title="A question" trigger={<Button>Ask</Button>} />
      <Button onClick={() => setOpen(true)}>More</Button>
      <Aside open={open} onClose={() => setOpen(false)} title="At the side">
        <p>All about it</p>
      </Aside>
    </Kept>
  );
}

describe("what is kept out of sight", () => {
  it.each(["Ask", "More"])("has no window open, nor when one is back (%s)", async (button) => {
    const { rerender } = render(<Section seen />);
    fireEvent.change(screen.getByLabelText("Half typed"), { target: { value: "winter" } });
    fireEvent.click(screen.getByRole("button", { name: button }));
    expect(await screen.findByRole("dialog")).toBeVisible();
    rerender(<Section seen={false} />);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    rerender(<Section seen />);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByLabelText("Half typed")).toHaveValue("winter");
    // And it opens again.
    fireEvent.click(screen.getByRole("button", { name: button }));
    expect(await screen.findByRole("dialog")).toBeVisible();
  });
});

describe("Dialog without a trigger", () => {
  it.each([false, true])("gives the focus back to what had it (taken out: %s)", async (gone) => {
    render(<PageWithWindow gone={gone} />);
    const add = screen.getByRole("button", { name: "Add" });
    add.focus();
    fireEvent.click(add);
    expect(add).not.toHaveFocus();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    await waitFor(() => expect(add).toHaveFocus());
  });
});

describe("ShownOnce", () => {
  it("copies what it shows, and says so", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    render(
      <ShownOnce label="Its password" value="kwm4t">
        You see it only now.
      </ShownOnce>,
    );
    expect(screen.getByRole("status", { name: "Its password" })).toHaveTextContent("kwm4t");
    fireEvent.click(screen.getByRole("button", { name: "Copy the password" }));
    expect(await screen.findByText("Copied")).toBeVisible();
    expect(writeText).toHaveBeenCalledWith("kwm4t");
    vi.unstubAllGlobals();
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

/** A finder that writes down what came of it. */
function Page({ found, did, inside }: { found: FinderGroup[]; did: string[]; inside?: string }) {
  const [words, setWords] = useState("");
  return (
    <Finder
      open
      onOpenChange={(open) => did.push(open ? "open" : "close")}
      title="What do you want to find?"
      placeholder="Find"
      words={words}
      onWords={setWords}
      inside={inside}
      groups={found}
      said={`${found[0]?.items.length} results`}
      onChoose={(i) => did.push(`choose ${i.id}`)}
      onInto={(i) => did.push(`into ${i.id}`)}
      onLeave={() => did.push("leave")}
    />
  );
}

describe("Finder", () => {
  const groups = (...ids: string[]): FinderGroup[] => [
    {
      label: "Go to",
      items: ids.map((id) => ({
        id,
        label: id,
        icon: null,
        href: `#${id}`,
        ...(id === "shop" && { into: "What you can do with shop" }),
      })),
    },
  ];

  function setup(first: FinderGroup[] = groups("shop", "blog", "mail"), inside?: string) {
    const did: string[] = [];
    const view = render(<Page found={first} did={did} inside={inside} />);
    const field = screen.getByRole("combobox", { name: "What do you want to find?" });
    const press = (key: string, init = {}) => fireEvent.keyDown(field, { key, ...init });
    const chosen = () => {
      const option = screen.getByRole("option", { selected: true });
      expect(field).toHaveAttribute("aria-activedescendant", option.id);
      return option.textContent;
    };
    return {
      did,
      field,
      press,
      chosen,
      find: (...ids: string[]) =>
        view.rerender(<Page found={groups(...ids)} did={did} inside={inside} />),
    };
  }

  it("has the focus in the field, and the first one chosen", () => {
    const { field, chosen } = setup();
    expect(field).toHaveFocus();
    expect(chosen()).toBe("shop");
    expect(screen.getByRole("status")).toHaveTextContent("3 results");
  });

  it("goes through them with the arrow keys, round and round, and opens one with Enter", () => {
    const { did, press, chosen } = setup();
    press("ArrowDown");
    expect(chosen()).toBe("blog");
    press("ArrowUp");
    press("ArrowUp");
    expect(chosen()).toBe("mail");
    press("ArrowDown");
    expect(chosen()).toBe("shop");
    press("Enter");
    // It ends a word in Japanese, and opens nothing.
    press("Enter", { isComposing: true });
    expect(did).toEqual(["choose shop"]);
  });

  it("keeps the one that was chosen while others come, and begins anew with other words", () => {
    const { field, press, chosen, find } = setup();
    press("ArrowDown");
    find("news", "shop", "blog");
    expect(chosen()).toBe("blog");
    fireEvent.change(field, { target: { value: "b" } });
    expect(chosen()).toBe("news");
  });

  it("goes into one with the right arrow key at the end of the words, and out with Backspace", () => {
    const { did, field, press } = setup(undefined, "Annas Tulips");
    press("ArrowRight");
    press("ArrowDown");
    press("ArrowRight");
    expect(did).toEqual(["into shop"]);
    press("Backspace");
    expect(did).toEqual(["into shop", "leave"]);
    fireEvent.change(field, { target: { value: "sh" } });
    press("Backspace");
    (field as HTMLInputElement).setSelectionRange(0, 0);
    press("ArrowRight");
    expect(did).toEqual(["into shop", "leave"]);
    fireEvent.click(screen.getByTitle("What you can do with shop"));
    fireEvent.click(screen.getByRole("button", { name: "Leave Annas Tulips" }));
    expect(did).toEqual(["into shop", "leave", "into shop", "leave"]);
  });

  it("leaves a click with Ctrl to the browser, which opens a new tab", () => {
    const { did } = setup();
    const blog = screen.getByRole("option", { name: "blog" });
    expect(blog).toHaveAttribute("href", "#blog");
    fireEvent.click(blog, { ctrlKey: true });
    expect(did).toEqual([]);
    fireEvent.click(blog);
    expect(did).toEqual(["choose blog"]);
  });

  it("marks what was typed, and says how it is behind the name", () => {
    setup([
      {
        label: "Go to",
        items: [
          { id: "a", label: "Annas Tulips", icon: null, marks: [[6, 9]], hint: "2 sites" },
          {
            id: "b",
            label: "Bert",
            icon: null,
            marks: [
              [3, 1],
              [0, 1],
              [0, 2],
            ],
          },
        ],
      },
    ]);
    const one = screen.getByRole("option", { name: /^Annas Tulips ?, ?2 sites$/ });
    expect(one.querySelector("mark")).toHaveTextContent("Tul");
    expect(screen.getByRole("option", { name: "Bert" }).querySelectorAll("mark")).toHaveLength(1);
  });

  it("opens what comes after an early Enter, unless somebody types on", () => {
    const did: string[] = [];
    const show = (words: string, items: string[], busy: boolean) => (
      <Finder
        open
        onOpenChange={() => {}}
        title="Find"
        placeholder=""
        words={words}
        onWords={() => {}}
        groups={[{ label: "Do", items: items.map((label) => ({ id: label, label, icon: null })) }]}
        busy={busy}
        said=""
        onChoose={(item) => did.push(item.id)}
      />
    );
    const { rerender } = render(show("mail", [], true));
    const enter = () => fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    enter();
    // Something that fits better may still come.
    rerender(show("mail", ["emails"], true));
    expect(did).toEqual([]);
    rerender(show("mail", ["mailbox", "emails"], false));
    expect(did).toEqual(["mailbox"]);
    rerender(show("mail", ["mailbox"], false));
    expect(did).toEqual(["mailbox"]);

    rerender(show("mailb", [], true));
    enter();
    rerender(show("mailbo", ["mailbox"], false));
    expect(did).toEqual(["mailbox"]);
    // Where nothing was found, nothing opens later.
    rerender(show("xyz", [], false));
    enter();
    rerender(show("xyz", ["mailbox"], false));
    expect(did).toEqual(["mailbox"]);
  });

  it("closes with Escape", () => {
    const { did } = setup();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    expect(did).toEqual(["close"]);
  });
});

function AsideUnderFinder({ said }: { said: string[] }) {
  const [open, setOpen] = useState(false);
  return (
    <Aside title="hello@example.com" open onClose={() => said.push("side")}>
      <Button onClick={() => setOpen(true)}>Find</Button>
      <Finder
        open={open}
        onOpenChange={() => said.push("finder")}
        title="Find or do"
        placeholder=""
        words=""
        onWords={() => {}}
        groups={[]}
        said=""
        onChoose={() => {}}
      />
    </Aside>
  );
}

it("closes what is on top with Escape, from the first moment", () => {
  const said: string[] = [];
  render(<AsideUnderFinder said={said} />);
  fireEvent.click(screen.getByRole("button", { name: "Find" }));
  fireEvent.keyDown(screen.getByRole("combobox"), { key: "Escape" });
  expect(said).toEqual(["finder"]);
});

function ListWithAside() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button onClick={() => setOpen(true)}>hello@example.com</Button>
      <Aside
        title="hello@example.com"
        description="12 messages"
        open={open}
        onClose={() => setOpen(false)}
      >
        Who reads it
      </Aside>
    </>
  );
}

describe("Aside", () => {
  it("opens one thing at the side, and gives the focus back to what opened it", async () => {
    render(<ListWithAside />);
    const opens = screen.getByRole("button", { name: "hello@example.com" });
    opens.focus();
    fireEvent.click(opens);
    const side = screen.getByRole("dialog", { name: "hello@example.com" });
    expect(side).toHaveAccessibleDescription("12 messages");
    fireEvent.click(within(side).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(opens).toHaveFocus());
  });
});

describe("Things", () => {
  it("says what each is, how full it is, and what one can do with it", () => {
    render(
      <Things label="Mailboxes">
        <Thing
          title={
            <a href="#hello" className={thingLink}>
              hello@example.com
            </a>
          }
          aside={<Used label="Room in hello" value={2} max={5} format={(n) => `${n} GB`} />}
          actions={<Button>Read it</Button>}
          opens
        >
          One phone reads it
        </Thing>
      </Things>,
    );
    const one = within(screen.getByRole("list", { name: "Mailboxes" })).getByRole("listitem");
    expect(within(one).getByRole("link", { name: "hello@example.com" })).toBeVisible();
    expect(within(one).getByRole("meter")).toHaveAttribute("aria-valuetext", "2 GB of 5 GB");
    expect(within(one).getByRole("button", { name: "Read it" })).toBeEnabled();
    expect(one).toHaveTextContent("One phone reads it");
  });

  it("says in words how each check is", () => {
    render(
      <Checks
        label="How it is"
        checks={[
          { id: "a", state: "good", title: "Mail comes here" },
          { id: "b", state: "better", title: "Others could write in your name", children: "Why" },
        ]}
      />,
    );
    const [a, b] = screen.getAllByRole("listitem");
    expect(a).toHaveTextContent("Good: Mail comes here");
    expect(b).toHaveTextContent("Could be better: Others could write in your nameWhy");
  });

  it("lets one choose a day, which is said in full", () => {
    const choose = vi.fn();
    const day = (id: string, top: string, n: number) => ({
      id,
      top,
      day: n,
      bottom: "Dec",
      label: `${top}, ${n} December`,
    });
    render(
      <Days
        legend="Which day"
        name="t"
        days={[day("a", "Today", 31), day("b", "Yesterday", 30)]}
        value="a"
        onChange={choose}
      />,
    );
    const group = within(screen.getByRole("group", { name: "Which day" }));
    expect(group.getByRole("radio", { name: "Today, 31 December" })).toBeChecked();
    fireEvent.click(group.getByRole("radio", { name: "Yesterday, 30 December" }));
    expect(choose).toHaveBeenCalledExactlyOnceWith("b");
  });
});
