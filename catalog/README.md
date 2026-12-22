# The app catalogue

Each folder is an app that people can install from the panel ([ADR-0027](../docs/adr/0027-app-catalogue-and-wordpress.md)). The files here are under Apache-2.0 and are built into the control plane.

| File | What |
|---|---|
| `manifest.yaml` | what the app is, what it needs, and what is generated for it |
| `compose.yaml` | the Compose file that is installed, with `${NAME}` for the values. Not for an app with an `installer` |

A manifest is data. It cannot name a command for the server to run.

## The manifest

| Key | What |
|---|---|
| `revision` | A number, from 1. **Raise it with every change to `compose.yaml`**: apps that are installed are then offered the new file |
| `notes` | From revision 2: what changed, in a sentence or two, for people who are offered the new file |
| `name`, `summary`, `website`, `licence` | Shown in the panel. The summary is one short sentence |
| `memory_mib`, `disk_mib` | What it takes once it runs, measured: its processes' memory, and its images with their first data |
| `serves` | The `service` and the container's `port` that the site leads to |
| `setup` | The `path` of the page to open after installing, and a `text` that says what to do there. The site is closed to visitors until its owner opens it to everyone |
| `variables` | The file's variables, each with a `name` and where its value is `from` |

An app that is installed into a site, and not run in containers, has these instead of `serves`, `setup` and `variables`:

| Key | What |
|---|---|
| `installer` | What installs it: code in the agent, which the manifest only names. `wordpress` or `laravel` |
| `languages` | For WordPress: those that it can be installed in, each with its `code` for the app and its `name` in the language itself. The first is the default |

A variable's value is from:

- `password`: 24 random letters and digits, kept as a secret;
- `hex-key`: 64 random hexadecimal digits, kept as a secret;
- `url`: the site's address, such as `https://blog.example.com`.

## The Compose file

- What [Innkeeper runs of a Compose file](../docs/admin/container-apps.md) applies.
- Name images by the version that upstream keeps compatible, such as `ghost:6-alpine`. Never `latest`: **Update images** would then jump to a new major version.
- Take Docker's official images from `public.ecr.aws/docker/library/`. Docker Hub lets a server without a login download only a few images each hour.
- No secret in the file: use a variable.
- An app must work without a mail server, and on a server without IPv6.

`go test ./internal/hosting/catalog` checks all of this. Install a new or changed app on a server before it is merged.
