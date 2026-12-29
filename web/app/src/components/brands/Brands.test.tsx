// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport, type Transport } from "@connectrpc/connect";
import {
  type Brand,
  BrandSchema,
  BrandService,
  ChangeBrandResponseSchema,
  CreateBrandResponseSchema,
  CustomerSchema,
  GiveCustomerResponseSchema,
  ListBrandsResponseSchema,
  LookAtNameServersResponseSchema,
  PictureKind,
  SetupService,
  TryColorResponseSchema,
} from "@innkeeper/api";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { Feature } from "../../lib/setup.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Brands } from "./Brands.tsx";
import { CustomerBrand } from "./CustomerBrand.tsx";

type Init = MessageInitShape<typeof BrandSchema>;

const show = (ui: ReactNode, transport: Transport) =>
  renderWithApi(<StepUpProvider>{ui}</StepUpProvider>, transport);

const own: Init = {
  id: "b0",
  first: true,
  host: "panel.example.com",
  url: "https://panel.example.com",
  customers: 3,
  people: 5,
  leadsHere: true,
  face: { saysInnkeeper: true },
};
const blue: Init = {
  id: "b1",
  name: "Blue Hosting",
  nameEntered: true,
  host: "panel.blue.example",
  url: "https://panel.blue.example",
  email: "hello@blue.example",
  customers: 1,
  people: 2,
  found: ["198.51.100.7"],
  records: [{ name: "panel.blue.example", type: "A", value: "203.0.113.5" }],
  face: { name: "Blue Hosting", saysInnkeeper: true },
};

const colors = {
  primary: "#0B5FFF",
  primaryHover: "#004CDB",
  onPrimary: "#FFFFFF",
  primaryText: "#0B5FFF",
  accent: "#A5CAFF",
  onAccent: "#2D2926",
  focus: "#0B5FFF",
};

function server(calls: unknown[], brands: Init[] = [own, blue], features: string[] = []) {
  let all: Brand[] = brands.map((b) => create(BrandSchema, b));
  const one = (id: string) => all.find((b) => b.id === id) as Brand;
  return createRouterTransport(({ service }) => {
    signedIn(service);
    service(SetupService, { getInstallation: () => ({ setupFinished: true, features }) });
    service(BrandService, {
      listBrands: () => create(ListBrandsResponseSchema, { brands: all }),
      createBrand: (r) => {
        calls.push(["create", r.name, r.host, r.email]);
        if (r.host === "panel")
          throw new ConnectError("enter a full host name", Code.InvalidArgument);
        all = [...all, create(BrandSchema, { ...blue, id: "b2", name: r.name, host: r.host })];
        return create(CreateBrandResponseSchema, { brand: one("b2") });
      },
      changeBrand: (r) => {
        calls.push(["change", r.id, r.name, r.host, r.email]);
        const moved = r.host !== "" && r.host !== one(r.id).host;
        return create(ChangeBrandResponseSchema, {
          newPasskeys: moved ? { emailed: 1, notReached: ["tom@example.com"] } : undefined,
        });
      },
      removeBrand: (r) => {
        calls.push(["remove", r.id]);
        throw new ConnectError(
          "it has customers: give them another brand first",
          Code.FailedPrecondition,
        );
      },
      lookAtBrand: (r) => {
        calls.push(["look", r.id]);
        all = all.map((b) => (b.id === r.id ? { ...b, leadsHere: true } : b));
        return { brand: one(r.id) };
      },
      tryColor: (r) =>
        create(TryColorResponseSchema, {
          color: r.color.toUpperCase(),
          light: colors,
          dark: colors,
          nearDanger: r.color === "#EE0000",
        }),
      setLook: (r) => {
        calls.push(["colour", r.id, r.color, r.saysInnkeeper]);
        return { brand: one(r.id) };
      },
      setPicture: (r) => {
        calls.push(["picture", r.id, r.kind, r.content.length]);
        return { brand: one(r.id) };
      },
      setSender: (r) => {
        const s = r.sender;
        calls.push(["sender", r.id, s?.address, s?.host, s?.port, s?.user, r.password]);
        if (s?.host === "relay.thief.example")
          throw new ConnectError("enter the password again", Code.InvalidArgument);
        const sender = s?.address ? { ...s, hasPassword: r.password !== "" } : undefined;
        all = all.map((b) => (b.id === r.id ? create(BrandSchema, { ...b, sender }) : b));
        return { brand: one(r.id) };
      },
      lookAtNameServers: (r) => {
        calls.push(["names", ...r.names]);
        return create(LookAtNameServersResponseSchema, {
          names: r.names.map((name, i) => {
            const found = i === 0 || calls.length > 1 ? ["203.0.113.5"] : [];
            return { name, addresses: ["203.0.113.5"], found, leadsThere: found.length > 0 };
          }),
        });
      },
      setNameServers: (r) => {
        calls.push(["servers", r.id, ...r.names]);
        all = all.map((b) =>
          b.id === r.id ? create(BrandSchema, { ...b, nameServers: r.names }) : b,
        );
        return { brand: one(r.id) };
      },
      openShop: (r) => {
        calls.push(["shop", r.id, r.open]);
        all = all.map((b) => (b.id === r.id ? { ...b, shopOpen: r.open } : b));
        return { brand: one(r.id) };
      },
      sendTest: (r) => {
        calls.push(["test", r.id]);
        return { address: "olive@example.com" };
      },
      giveCustomer: (r) => {
        calls.push(["give", r.customerId, r.brandId]);
        return create(GiveCustomerResponseSchema, { newPasskeys: { emailed: 2 } });
      },
    });
  });
}

const item = async (name: string) => {
  const list = await screen.findByRole("list", { name: "Brands" });
  const all = within(list).getAllByRole("listitem");
  const found = all.find((li) => within(li).queryByRole("heading", { name }));
  if (!found) throw new Error(`no brand ${name}`);
  return within(found);
};

describe("Brands", () => {
  it("shows what is there, and what to enter in the DNS", async () => {
    const calls: unknown[] = [];
    const { container } = show(<Brands />, server(calls));
    const first = await item("Your own");
    expect(first.getByText("3 customers · 5 people with an account")).toBeVisible();
    expect(first.queryByRole("button", { name: /Remove/ })).toBeNull();
    const second = await item("Blue Hosting");
    expect(second.getByText("Does not lead here")).toBeVisible();
    expect(second.getByText(/It leads to 198.51.100.7 now/)).toBeVisible();
    expect(second.getByText("panel.blue.example A 203.0.113.5")).toBeVisible();
    expect(second.getByText("Customers write to hello@blue.example.")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(second.getByRole("button", { name: "Look again" }));
    expect(await screen.findByText("Leads here")).toBeVisible();
    expect(calls).toEqual([["look", "b1"]]);
  });

  it("says from where its emails come, and tries that out", async () => {
    const calls: unknown[] = [];
    const { container } = show(<Brands />, server(calls));
    expect((await item("Your own")).queryByRole("button", { name: /emails/ })).toBeNull();
    const second = await item("Blue Hosting");
    expect(
      second.getByText("Its emails have its name, and the address that yours come from."),
    ).toBeVisible();
    fireEvent.click(second.getByRole("button", { name: "Change the emails of Blue Hosting" }));
    const form = within(second.getByRole("form", { name: "Emails of Blue Hosting" }));
    fireEvent.change(form.getByLabelText("Its emails are from"), {
      target: { value: "panel@blue.example" },
    });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(
      await second.findByText("Its emails come from panel@blue.example, through your relay."),
    ).toBeVisible();
    fireEvent.click(await form.findByRole("button", { name: "Send a test" }));
    expect(await form.findByText(/The relay took an email to olive@example.com/)).toBeVisible();

    fireEvent.click(form.getByLabelText("It has a relay of its own"));
    fireEvent.change(form.getByLabelText("Relay"), { target: { value: "relay.thief.example" } });
    fireEvent.change(form.getByLabelText("User name"), { target: { value: "blue" } });
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByText("Enter the password again.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Relay"), { target: { value: "smtp.blue.example" } });
    fireEvent.change(form.getByLabelText("Password"), { target: { value: "h1dden" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(
      await second.findByText(
        "Its emails come from panel@blue.example, through smtp.blue.example.",
      ),
    ).toBeVisible();
    await waitFor(() => expect(form.getByLabelText("Password")).toHaveValue(""));
    expect(calls).toEqual([
      ["sender", "b1", "panel@blue.example", "", 0, "", ""],
      ["test", "b1"],
      ["sender", "b1", "panel@blue.example", "relay.thief.example", 587, "blue", ""],
      ["sender", "b1", "panel@blue.example", "smtp.blue.example", 587, "blue", "h1dden"],
    ]);
  });

  it("gives the name servers names of its own, once they lead here", async () => {
    const calls: unknown[] = [];
    const { container } = show(<Brands />, server(calls));
    expect((await item("Your own")).queryByRole("button", { name: /name servers/ })).toBeNull();
    const second = await item("Blue Hosting");
    expect(second.getByText("Its name servers have your names.")).toBeVisible();
    fireEvent.click(
      second.getByRole("button", { name: "Change the name servers of Blue Hosting" }),
    );
    const form = within(second.getByRole("form", { name: "Name servers of Blue Hosting" }));
    fireEvent.change(form.getByLabelText("Names of the name servers"), {
      target: { value: "ns1.blue.example, ns2.blue.example\n" },
    });
    fireEvent.click(form.getByRole("button", { name: "Look where they lead" }));
    expect(await form.findByText("Does not lead there")).toBeVisible();
    expect(form.queryByRole("button", { name: "Use them" })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Look again" }));
    fireEvent.click(await form.findByRole("button", { name: "Use them" }));
    expect(
      await second.findByText("Its name servers are ns1.blue.example and ns2.blue.example."),
    ).toBeVisible();
    fireEvent.click(
      second.getByRole("button", { name: "Change the name servers of Blue Hosting" }),
    );
    fireEvent.click(second.getByRole("button", { name: "Use your own names" }));
    expect(await second.findByText("Its name servers have your names.")).toBeVisible();
    const names = ["ns1.blue.example", "ns2.blue.example"];
    expect(calls).toEqual([
      ["names", ...names],
      ["names", ...names],
      ["servers", "b1", ...names],
      ["servers", "b1"],
    ]);
  });

  it("opens the shop at its address, if there is something to sell", async () => {
    const calls: unknown[] = [];
    show(<Brands />, server(calls));
    const second = await item("Blue Hosting");
    expect(second.queryByText(/shop/)).toBeNull();
    cleanup();
    show(<Brands />, server(calls, [own, blue], [Feature.Commerce]));
    const sells = await item("Blue Hosting");
    expect(await sells.findByText("Its shop is closed.")).toBeVisible();
    fireEvent.click(sells.getByRole("button", { name: "Open the shop of Blue Hosting" }));
    expect(await sells.findByText("Its shop is open while yours is.")).toBeVisible();
    fireEvent.click(sells.getByRole("button", { name: "Close the shop of Blue Hosting" }));
    expect(await sells.findByText("Its shop is closed.")).toBeVisible();
    expect(calls).toEqual([
      ["shop", "b1", true],
      ["shop", "b1", false],
    ]);
  });

  it("says why its emails do not go out", async () => {
    const sender = {
      address: "panel@blue.example",
      problem: "relay.example.com does not take it.",
    };
    show(<Brands />, server([], [own, { ...blue, sender }]));
    expect(await screen.findByText("Its emails do not go out")).toBeVisible();
    expect(screen.getByText(/relay.example.com does not take it\. The last one/)).toBeVisible();
  });

  it("adds one", async () => {
    const calls: unknown[] = [];
    show(<Brands />, server(calls, [own]));
    fireEvent.click(await screen.findByRole("button", { name: "Add a brand" }));
    const form = within(screen.getByRole("form", { name: "Another brand" }));
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "Red" } });
    fireEvent.change(form.getByLabelText("Address of its panel"), { target: { value: "panel" } });
    fireEvent.click(form.getByRole("button", { name: "Add it" }));
    expect(await form.findByText("Enter a full host name.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Address of its panel"), {
      target: { value: "panel.red.example" },
    });
    fireEvent.click(form.getByRole("button", { name: "Add it" }));
    expect((await item("Red")).getByRole("link", { name: "panel.red.example" })).toBeVisible();
    expect(calls).toEqual([
      ["create", "Red", "panel", ""],
      ["create", "Red", "panel.red.example", ""],
    ]);
  });

  it("says what another address means for the people", async () => {
    const calls: unknown[] = [];
    const { container } = show(<Brands />, server(calls));
    fireEvent.click(
      (await item("Blue Hosting")).getByRole("button", {
        name: "Change the names of Blue Hosting",
      }),
    );
    const form = within(screen.getByRole("form", { name: "Names of Blue Hosting" }));
    expect(form.queryByText(/They are signed out/)).toBeNull();
    fireEvent.change(form.getByLabelText("Address of its panel"), {
      target: { value: "my.blue.example" },
    });
    expect(form.getByText(/2 people have an account at panel.blue.example/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/One person gets an email now/)).toBeVisible();
    expect(
      screen.getByText(/tom@example.com: nobody has shown that this address is theirs/),
    ).toBeVisible();
    expect(calls).toEqual([
      ["change", "b1", "Blue Hosting", "my.blue.example", "hello@blue.example"],
    ]);
  });

  it("changes the name of the first one, and never its address", async () => {
    const calls: unknown[] = [];
    show(<Brands />, server(calls));
    fireEvent.click(
      (await item("Your own")).getByRole("button", { name: "Change the names of Your own" }),
    );
    const form = within(screen.getByRole("form", { name: "Names of your own" }));
    expect(form.queryByLabelText("Address of its panel")).toBeNull();
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "Green" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toEqual([["change", "b0", "Green", "", ""]]));
  });

  it("shows a colour on both grounds before it is saved", async () => {
    const calls: unknown[] = [];
    const { container } = show(<Brands />, server(calls));
    fireEvent.click(
      (await item("Blue Hosting")).getByRole("button", { name: "Change the look of Blue Hosting" }),
    );
    const form = within(screen.getByRole("form", { name: "Colour of Blue Hosting" }));
    expect(form.queryByText("On a dark ground")).toBeNull();
    fireEvent.change(form.getByLabelText("Colour"), { target: { value: "#EE0000" } });
    expect(await form.findByText("On a dark ground")).toBeVisible();
    expect(form.getByText(/close to the red of buttons that delete/)).toBeVisible();
    expect(form.getByText(/would be hard to read/)).toBeVisible();
    fireEvent.change(form.getByLabelText("Choose the colour"), { target: { value: "#0b5fff" } });
    await waitFor(() => expect(form.queryByText(/close to the red/)).toBeNull());
    fireEvent.click(form.getByRole("checkbox", { name: /run on Innkeeper/ }));
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Save the colour" }));
    await waitFor(() => expect(calls).toEqual([["colour", "b1", "#0B5FFF", false]]));
  });

  it("takes a logo, and gives it back", async () => {
    const calls: unknown[] = [];
    const logo = { url: "/brand/picture/1.png", width: 480, height: 160 };
    show(<Brands />, server(calls, [own, { ...blue, face: { name: "Blue Hosting", logo } }]));
    fireEvent.click(
      (await item("Blue Hosting")).getByRole("button", { name: "Change the look of Blue Hosting" }),
    );
    expect(screen.getByAltText("Logo of Blue Hosting")).toHaveAttribute("src", logo.url);
    const choose = (label: string, size: number) =>
      fireEvent.change(screen.getByLabelText(label), {
        target: { files: [new File([new Uint8Array(size)], "x.png", { type: "image/png" })] },
      });
    choose("Icon", (1 << 20) + 1);
    expect(await screen.findByText(/too large: 1 MB is the most/)).toBeVisible();
    choose("Icon", 100);
    await waitFor(() => expect(calls).toEqual([["picture", "b1", PictureKind.ICON, 100]]));
    fireEvent.click(screen.getByRole("button", { name: "Take it away" }));
    await waitFor(() => expect(calls[1]).toEqual(["picture", "b1", PictureKind.LOGO, 0]));
  });

  it("says why one cannot go", async () => {
    const calls: unknown[] = [];
    show(<Brands />, server(calls));
    const li = await item("Blue Hosting");
    fireEvent.click(li.getByRole("button", { name: "Remove Blue Hosting" }));
    fireEvent.click(li.getByRole("button", { name: "Remove Blue Hosting" }));
    expect(await li.findByText(/give them another brand first/)).toBeVisible();
    fireEvent.click(li.getByRole("button", { name: "Keep it" }));
    expect(calls).toEqual([["remove", "b1"]]);
  });
});

describe("CustomerBrand", () => {
  const customer = create(CustomerSchema, { id: "c1", name: "Annas Bakery", brandId: "b0" });

  it("is not there with one brand", async () => {
    show(
      <>
        <p>there</p>
        <CustomerBrand customer={customer} canManage onChange={async () => undefined} />
      </>,
      server([], [own]),
    );
    expect(await screen.findByText("there")).toBeVisible();
    expect(screen.queryByRole("heading", { name: "Brand" })).toBeNull();
  });

  it("gives them another, and says what that means", async () => {
    const calls: unknown[] = [];
    let changed = 0;
    const { container } = show(
      <CustomerBrand
        customer={customer}
        canManage
        onChange={async () => {
          changed++;
        }}
      />,
      server(calls),
    );
    expect(await screen.findByText(/knows you as Your own, at panel.example.com/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Give them this brand" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Give them another"), { target: { value: "b1" } });
    expect(
      screen.getByText(/the people of Annas Bakery sign in at panel.blue.example/),
    ).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Give them this brand" }));
    expect(await screen.findByText(/2 people get an email now/)).toBeVisible();
    expect(calls).toEqual([["give", "c1", "b1"]]);
    expect(changed).toBe(1);
  });
});
