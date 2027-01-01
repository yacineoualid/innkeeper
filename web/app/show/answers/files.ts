// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  type FileEntrySchema,
  type FileService,
  FileType,
  FtpService,
  SshKeyService,
} from "@innkeeper/api";
import { ago, day, hour, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

type Entry = MessageInitShape<typeof FileEntrySchema> & { name: string };

const bytes = (text: string) => new TextEncoder().encode(text);

const functions = `<?php
// The colours of the shop
add_action( 'wp_enqueue_scripts',
  function () {
    wp_enqueue_style(
      'tulips', get_stylesheet_uri()
    );
  } );

// Bulbs are sent from September on
add_filter( 'tulips_ships_from',
  fn () => 'September' );
`;

const tulips = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 200"><rect width="320" height="200" fill="#F3E3D3"/><g fill="none" stroke="#4E7A3A" stroke-width="6"><path d="M90 200V96M160 200V76M230 200V104"/></g><g fill="#B4304A"><path d="M66 62q24 20 24-14 0 34 24 14v22q0 22-24 22t-24-22z"/><path d="M206 70q24 20 24-14 0 34 24 14v22q0 22-24 22t-24-22z"/></g><path fill="#E0A21B" d="M136 40q24 20 24-14 0 34 24 14v24q0 22-24 22t-24-22z"/></svg>`;

/** What is in each file that has something to show. */
const contents = new Map<string, Uint8Array>();

const file = (
  name: string,
  size: number,
  modified: ReturnType<typeof ago>,
  mode = 0o644,
): Entry => ({
  name,
  type: FileType.FILE,
  size: BigInt(size),
  mode,
  modified,
});
const folder = (name: string, modified = ago(48 * day)): Entry => ({
  name,
  type: FileType.DIRECTORY,
  mode: 0o755,
  modified,
});

const theme = "sites/shop/public/wp-content/themes/tulips";
/** The files of Annas Tulips, folder by folder. Whoever looks around can change them. */
const tree = new Map<string, Entry[]>([
  ["", [folder("sites", ago(3 * day)), file("notes.txt", 2140, ago(8 * day))]],
  ["sites", [folder("journal", ago(9 * day)), folder("shop", ago(3 * day))]],
  ["sites/shop", [folder("public", ago(day))]],
  ["sites/journal", [folder("public", ago(9 * day))]],
  [
    "sites/shop/public",
    [
      folder("wp-admin"),
      folder("wp-content", ago(day)),
      folder("wp-includes"),
      file("index.php", 405, ago(400 * day)),
      file("wp-config.php", 3120, ago(1000 * day), 0o600),
      file("wp-login.php", 51_400, ago(48 * day)),
    ],
  ],
  ["sites/journal/public", [folder("wp-content"), file("index.php", 405, ago(400 * day))]],
  [
    "sites/shop/public/wp-content",
    [folder("plugins", ago(2 * day)), folder("themes", ago(day)), folder("uploads", ago(hour))],
  ],
  ["sites/shop/public/wp-content/themes", [folder("tulips", ago(day))]],
  [
    theme,
    [
      folder("assets"),
      folder("parts"),
      folder("templates", ago(27 * day)),
      file("footer.php", 2100, ago(48 * day)),
      file("front-page.php", 6200, ago(day + 5 * hour)),
      file("functions.php", functions.length, ago(14 * hour)),
      file("readme.txt", 1040, ago(48 * day)),
      file("style.css", 14_300, ago(day + 6 * hour)),
      file("tulips.svg", tulips.length, ago(48 * day)),
    ],
  ],
]);
contents.set(`${theme}/functions.php`, bytes(functions));
contents.set(`${theme}/tulips.svg`, bytes(tulips));
contents.set(
  "notes.txt",
  bytes("To do before the fair:\n- new pictures for the front page\n- prices of the bulbs\n"),
);

const split = (path: string): [dir: string, name: string] => {
  const at = path.lastIndexOf("/");
  return at < 0 ? ["", path] : [path.slice(0, at), path.slice(at + 1)];
};

const put = (path: string, entry: Entry) => {
  const [dir] = split(path);
  tree.set(
    dir,
    [...(tree.get(dir) ?? []).filter((e) => e.name !== entry.name), entry].sort((a, b) =>
      a.type === b.type ? a.name.localeCompare(b.name) : a.type === FileType.DIRECTORY ? -1 : 1,
    ),
  );
};
const take = (path: string) => {
  const [dir, name] = split(path);
  const was = tree.get(dir)?.find((e) => e.name === name);
  tree.set(
    dir,
    (tree.get(dir) ?? []).filter((e) => e.name !== name),
  );
  return was;
};

/** What was unpacked into a site's folder. */
export function unpackedInto(site: string) {
  const at = `sites/${site}/public`;
  put(`${at}/src`, folder("src", ago(0)));
  put(`${at}/index.html`, file("index.html", 5400, ago(0)));
  put(`${at}/package.json`, file("package.json", 640, ago(0)));
}

/** What is in a folder; nothing for one that nobody has made up. */
export const listed = (path: string): Entry[] => tree.get(path) ?? [];

/** The answers about files, without those that belong to a site that is being made. */
export const filesHere: Parameters<typeof made<typeof FileService>>[1] = {
  readFile: (r) => {
    const [dir, name] = split(r.path);
    const entry = tree.get(dir)?.find((e) => e.name === name);
    return {
      content: contents.get(r.path) ?? bytes("<?php\n// Silence is golden.\n"),
      mode: entry?.mode,
      modified: entry?.modified,
    };
  },
  writeFile: (r) => {
    contents.set(r.path, r.content);
    put(r.path, file(split(r.path)[1], r.content.length, ago(0)));
    return {};
  },
  makeDirectory: (r) => {
    const [dir, name] = split(r.path);
    if (tree.get(dir)?.some((e) => e.name === name)) {
      throw new ConnectError(
        "a file or folder of that name is there already",
        Code.InvalidArgument,
      );
    }
    put(r.path, folder(name, ago(0)));
    return {};
  },
  renameFile: (r) => {
    const was = take(r.from);
    if (was) put(r.to, { ...was, name: split(r.to)[1] });
    return {};
  },
  deleteFile: (r) => {
    take(r.path);
    return {};
  },
  changeFileMode: (r) => {
    const was = take(r.path);
    if (was) put(r.path, { ...was, mode: r.mode });
    return {};
  },
  createDownload: () => ({ url: "#download" }),
  findFiles: (r) => ({
    files: [...tree].flatMap(([dir, all]) =>
      dir.startsWith(r.path)
        ? all
            .filter((e) => e.name.toLowerCase().includes(r.name.toLowerCase()))
            .map((entry) => ({ path: dir ? `${dir}/${entry.name}` : entry.name, entry }))
        : [],
    ),
  }),
};

/** Those who get in otherwise. */
export function ways(): Made[] {
  let accounts = [
    {
      id: "ftp1",
      login: "mira@annas-tulips",
      folder: "sites/shop",
      hasPassword: true,
      lastUsed: dayOf(1),
      createdAt: ago(58 * day),
    },
    {
      id: "ftp2",
      login: "camera@annas-tulips",
      folder: "sites/shop/public/live",
      hasPassword: true,
      lastUsed: dayOf(0),
      createdAt: ago(220 * day),
    },
  ];
  return [
    made(FtpService, {
      listFtpAccounts: (r) => ({
        on: true,
        most: 50,
        watchedSince: dayOf(400),
        connection: { host: "fra-1.nordlicht.example", port: 21, implicitPort: 990 },
        accounts: accounts.map((a) => ({ ...a, projectId: r.projectId })),
      }),
      removeFtpAccount: (r) => {
        accounts = accounts.filter((a) => a.id !== r.id);
        return {};
      },
      setFtpPassword: () => ({ password: "h7wq2-p4nzk-8vtrd-m3xcs" }),
      listFtpConnections: () => ({
        connections: [
          { id: "c1", ftpAccountId: "ftp2", address: "198.51.100.23", since: ago(4 * minute) },
        ],
      }),
    }),
    made(SshKeyService, {
      listSshKeys: (r) => ({
        connection: {
          user: r.projectId,
          host: "fra-1.nordlicht.example",
          port: 22,
          hostKeys: ["ED25519 SHA256:uWm3Zr0qkO2bB8xYtCfN5sVhLpJ7aDgE1iRnQeT4oKc"],
        },
        keys: [
          {
            projectId: r.projectId || "blog",
            projectName: r.projectId || "blog",
            id: "k1",
            name: "Tom's laptop",
            type: "ssh-ed25519",
            fingerprint: "SHA256:4tHq0sLw8xZ2nVcR6yB1mJkP9dFgU3aEoT5iXrN7vQs",
            createdBy: "Tom Berg",
            createdAt: ago(58 * day),
          },
        ],
      }),
    }),
  ];
}

const dayOf = (back: number) =>
  new Date(Date.now() - back * 24 * 60 * 60 * 1000).toISOString().slice(0, 10);
