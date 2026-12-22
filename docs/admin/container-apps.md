# Container apps

A project can run an app from its **Compose file** (`docker-compose.yml` or `compose.yaml`), the format in which most container apps are published ([ADR-0026](../adr/0026-compose-apps.md)). They are managed in the panel, on the project's page, under **Container apps**.

> **Not running yet.** This version reads, checks and saves container apps, and sends them to the server. The agent does not run containers yet: an app shows **Degraded**, `ContainersNotRunYet`. The next part of slice 7 runs them.

## Who can do what

| Role | See apps, their files and variables | Create, change and remove them, and set registry logins |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes, but not secrets' values or passwords | |

## Creating an app

1. **New container app**, and a name: 2 to 32 lowercase letters, digits and hyphens. It cannot be changed later.
2. Paste the Compose file. Innkeeper reads it as you type, and shows its services, what in it has no effect, and what must change before it can be saved.
3. Fill in the variables that the file uses.

A project can have **10** container apps. An app can have **20** services, with **40** ports together; its file can have 256 KiB.

## Variables and secrets

Where the file has `${NAME}`, Innkeeper puts the value of the app's variable `NAME`. Compose's other forms work too: `${NAME:-value}` for a default, `${NAME:?message}` for one that the file needs. `$$` is a plain `$`.

- A **secret** is sealed with the control plane's key, and never shown again. The file that is saved holds its name only.
- A secret can be used in a service's `environment` only, also as a part of a value, such as `postgres://app:${DB_PASSWORD}@db/app`. Elsewhere it would end up where others can read it, so the file is refused. A command that a shell runs in the container can read it from there, with two dollars: `redis-cli -a "$$REDIS_PASSWORD" ping`.
- `environment` with a name alone (`- API_KEY`) takes the app's variable of that name.
- Leave a secret's field empty to keep it. An emptied setting is removed, and the file's own default counts.

## What Innkeeper runs of a Compose file

**Used**: `image`, `command`, `entrypoint`, `environment`, `ports`, `expose`, `volumes`, `tmpfs`, `configs` with their text in `content`, `depends_on`, `links`, `healthcheck`, `restart`, `user`, `working_dir`, `hostname`, `init`, `read_only`, `shm_size`, `stop_signal`, `stop_grace_period`, `cap_drop`, and memory and process limits (`mem_limit`, `pids_limit`, `deploy.resources.limits`).

**No effect**, and the panel says so: `container_name`, `labels`, `networks` (all the services of an app meet on one network), `logging`, `platform`, CPU limits, `ulimits`, `pull_policy` and a few more. A service with `profiles` is left out.

**Refused**, with the reason:

| In the file | Instead |
|---|---|
| `build` | Give an image built elsewhere, or run your code as a [web app](processes.md) |
| `env_file`, `extends`, `include`, `configs` with a `file` | Put it in the file itself: Innkeeper opens no file that it names |
| Folders outside the app's own, such as `/etc` or `../data` | A path that starts with `./`, or a named volume |
| `/var/run/docker.sock` | None: who holds it can run anything on the server |
| `privileged`, `cap_add`, `devices`, `security_opt`, `sysctls`, `network_mode: host`, `pid: host` and the like | None: a container gets no rights over the server |
| Volumes without a name, such as `- /data` | Name it, so that its data is kept: `- data:/data`, with `data:` under `volumes` |
| External volumes and networks | An app has its own |
| `secrets` | A secret variable of the app, in `environment` |
| `extra_hosts` | None. A container cannot reach what listens on the server's loopback only, such as the project's own databases |
| UDP ports; more than one replica | None |

A key that this version of Innkeeper does not know is refused too.

## Ports

The file's ports on the server's side (the `8080` of `8080:80`) are not opened, so two apps cannot want the same one. Innkeeper gives each port of a service one on the server's loopback, from 20000 to 29999, which stays the same while the file has that port. Sites will lead to it.

## Data

- **Named volumes** keep an app's data over restarts and updates.
- **Files and folders** such as `./config` are in `~/containers/<app>/`, in the project's home, where the file manager and SFTP reach them.

**Remove** asks whether the data in the volumes goes too. Kept volumes are there again for an app of the same name in the project. The folder in the home stays either way. Removing the project removes everything.

## Registry logins

Private images need a login for their registry, such as `ghcr.io`: its name, a user name, and a password or, better, an access token that may only read. It is sealed, never shown again, and used for all the project's apps. Docker Hub (`docker.io`) also allows more downloads with a login.

## Audit log

Creating, changing and removing an app is recorded, with its services and images, and the names of the variables that changed, never their values. So is setting and removing a registry login, without its password.
