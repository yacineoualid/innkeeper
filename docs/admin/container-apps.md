# Container apps

A project can run an app from its **Compose file** (`docker-compose.yml` or `compose.yaml`), the format in which most container apps are published ([ADR-0026](../adr/0026-compose-apps.md)). They are managed in the panel, on the project's page, under **Container apps**.

> **Not all there yet.** Container apps run on the server, but sites cannot lead to them yet, and the panel has no log view and no start, stop and restart for them. Those come with the next parts of slice 7.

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

## Running

The server runs the containers with Podman, as the project's user and within the project's limits. The agent installs Podman from the distribution with the first container app, which takes a minute or two. Each service starts with the server, and starts again if it ends:

| In the file | What happens when the service ends |
|---|---|
| `restart: always` or `unless-stopped` | It starts again after 5 seconds |
| `restart: on-failure`, or nothing | The same if it ended with an error. If it ended well, it has done its work and stays ended |
| `restart: "no"` | It stays ended |

A service that ends 5 times within 5 minutes is left alone for 5 minutes. The panel shows why, with its last lines of output.

| State | What it means |
|---|---|
| **Running** | Every service runs and passes its health check, or has done its work. |
| **Degraded**, `Downloading` | The server downloads an image. What ran before goes on meanwhile. |
| **Degraded**, `Waiting` | A service waits for another, as its `depends_on` says. |
| **Degraded**, `Starting` | A service has not passed its health check yet. |
| **Degraded**, `Unhealthy` | A service does not pass its health check. As in Compose, it is not restarted for it. |
| **Degraded**, `Restarting` | A service ended, and starts again in a few seconds. |
| **Failed**, `ServiceStopped` | A service ended too often, or with an error and without a restart. |
| **Failed**, `ImageNotDownloaded` | A registry refused an image, or could not be reached. The server tries again after 5 minutes, or an hour if there were too many downloads; saving a change tries at once. |
| **Failed**, `PodmanNotInstalled` | The distribution's packages could not be installed; the reason is shown. |

- **A change** restarts the services it touches, and no others. A new service can be reached by its name at once.
- **Health checks** come from the file, or from the image if the file has none. Until the first one passes, the panel says that the service is starting.
- **Images stay the same**: a restart uses the image that is there, also when a newer one has the same tag.
- **Nothing is kept in a container** when it starts again. What must stay goes in a volume or a folder.
- **From a container**, the internet can be reached, and the app's other services by their names. What listens on the server's loopback only cannot.
- **A container that runs as another user** than root, as most databases do, writes files that belong to none of the server's users. In a folder of the home, the project cannot change them in the file manager; use a named volume for such data.
- **A single file** such as `./app.conf` keeps its old text for a running container when the file manager saves it, as a save replaces the file. Mount its folder instead, or save the app again with a change that restarts the service.
- **A folder that is a link** is refused: the container would see where the link leads. A folder that is missing is made, as Docker does.
- `sudo` and other programs that gain rights do not work in a container.

## Ports

The file's ports on the server's side (the `8080` of `8080:80`) are not opened, so two apps cannot want the same one. Innkeeper gives each port of a service one on the server's loopback, from 20000 to 29999, which stays the same while the file has that port. Only the project itself, the edge and the administrator can connect to it, and nobody from outside the server. Sites will lead to it.

## Data

- **Named volumes** keep an app's data over restarts and updates. They are in `/home/.innkeeper/containers/<project>`, with the project's images, where the project's own programs cannot reach them.
- **Files and folders** such as `./config` are in `~/containers/<app>/`, in the project's home, where the file manager and SFTP reach them.

**Remove** asks whether the data in the volumes goes too. Kept volumes are there again for an app of the same name in the project. The folder in the home stays either way. Removing the project removes everything.

## Registry logins

Private images need a login for their registry, such as `ghcr.io`: its name, a user name, and a password or, better, an access token that may only read. It is sealed, never shown again, and used for all the project's apps. Docker Hub (`docker.io`) also allows more downloads with a login.

## Audit log

Creating, changing and removing an app is recorded, with its services and images, and the names of the variables that changed, never their values. So is setting and removing a registry login, without its password.
