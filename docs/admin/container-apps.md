# Container apps

A project can run an app from its **Compose file** (`docker-compose.yml` or `compose.yaml`), the format in which most container apps are published ([ADR-0026](../adr/0026-compose-apps.md)). They are managed in the panel, in the project's **Apps and databases**, in [one list](processes.md#the-page) with all else that runs. Some apps need no file: the [app catalogue](app-catalogue.md) sets them up for you.

## Who can do what

| Role | See apps, their files, variables and logs | Create, change, start, stop, update and remove them, and set registry logins |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes, but not secrets' values or passwords | |

## Creating an app

1. **Add an app**, **One with a Compose file**, and a name: 2 to 32 lowercase letters, digits and hyphens. It cannot be changed later.
2. Paste the Compose file. Innkeeper reads it as you type, and shows its services, what in it has no effect, and what must change before it can be saved.
3. Fill in the variables that the file uses.

A project can have **10** container apps. An app can have **20** services, with **40** ports together; its file can have 256 KiB.

## Variables and secrets

Where the file has `${NAME}`, Innkeeper puts the value of the app's variable `NAME`. Compose's other forms work too: `${NAME:-value}` for a default, `${NAME:?message}` for one that the file needs. `$$` is a plain `$`.

- A **secret** is sealed with the control plane's key, and never shown again. The file that is saved holds its name only.
- A secret can be used in a service's `environment` only, also as a part of a value, such as `postgres://app:${DB_PASSWORD}@db/app`. Elsewhere it would end up where others can read it, so the file is refused. A command that a shell runs in the container can read it from there, with two dollars: `redis-cli -a "$$REDIS_PASSWORD" ping`.
- **Do not write passwords or tokens in `command`** or in the file itself. Innkeeper keeps a command out of what other projects can read, but the file is shown to everyone who can see the project.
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

The panel shows how each **service** does:

| Service | What it means |
|---|---|
| **Running** | It runs, and passes its health check if it has one. |
| **Waiting** | It waits for another service, as its `depends_on` says. |
| **Starting** | Its container starts, or has not passed its health check yet. |
| **Unhealthy** | It does not pass its health check. As in Compose, it is not restarted for it. |
| **Restarting** | It ended, and starts again in a few seconds. |
| **Finished** | It ended well, and has done its work. |
| **Failed** | It ended too often, or with an error and without a restart. |
| **Stopped** | It does not run: you stopped the app, or it was not started yet. |

The **app** itself **runs** when every service runs or has finished. Otherwise it **has trouble**, or **does not run** if a service failed. It also has reasons of its own:

| App | What it means |
|---|---|
| **Degraded**, `Downloading` | The server downloads an image. What ran before goes on meanwhile. |
| **Degraded**, `Stopping` | You stopped it, and its services are ending. |
| **Failed**, `ImageNotDownloaded` | A registry refused an image, or could not be reached. The server tries again after 5 minutes. After too many downloads it waits 10 minutes, or an hour for Docker Hub. Saving a change tries at once. |
| **Failed**, `PodmanNotInstalled` | The distribution's packages could not be installed; the reason is shown. |

- **A change** restarts the services it touches, and no others. A new service can be reached by its name at once.
- **Health checks** come from the file, or from the image if the file has none. Until the first one passes, the panel says that the service is starting.
- **Images stay the same** until you [update them](#updating-images): a restart uses the image that is there, also when a newer one has the same tag.
- **Nothing is kept in a container** when it starts again. What must stay goes in a volume or a folder.
- **From a container**, the internet can be reached, and the app's other services by their names. What listens on the server's loopback only cannot.
- **A container that runs as another user** than root, as most databases do, writes files that belong to none of the server's users. In a folder of the home, the project cannot change them in the file manager; use a named volume for such data.
- **A single file** such as `./app.conf` keeps its old text for a running container when the file manager saves it, as a save replaces the file. Mount its folder instead, or save the app again with a change that restarts the service.
- **A folder that is a link** is refused: the container would see where the link leads. A folder that is missing is made, as Docker does.
- `sudo` and other programs that gain rights do not work in a container.

## Start, stop and restart

- **Stop** ends an app's services until you start it again, over a restart of the server too. It keeps its file, its data and its ports. You can change a stopped app; the change takes effect when it starts.
- **Restart**, on the app, restarts all its services, in the order that `depends_on` gives, also those that had finished. On a service, it restarts that one only.

How long a service gets to end is its `stop_grace_period`, 10 seconds without one. Then the server ends it.

## Domains and HTTPS

An app is reached through a site of the same project, in its **Sites** section:

- **A whole domain**: choose *An app* as what the site runs, when you create it or later under **What it runs**, and pick the service and its port, such as `blog: web (port 80)`.
- **One path** of any site, such as `/shop`: **Add path route**, with the service and its port. The path reaches the app as it is.

The site's domains get their certificates as those of any site do, and the app needs none of its own. It gets plain HTTP from the server, with the visitor's address and the scheme in the `X-Forwarded-For` and `X-Forwarded-Proto` headers. Many apps have a setting for their public address or for trusted proxies; without it, they may write links that start with `http://`. The proxy's address, as the app sees it, is in `10.223.0.0/16`.

The list has every port that the file gives a service, under `ports` or `expose`. Pick one that speaks HTTP: a database's does not.

While a site uses a port, a new version of the app's file must keep the port. Change the site first. Removing the app removes the sites that it serves; a path of another site must be removed first. While the app is stopped, the site answers with an error.

## Updating images

**Get newer images**, on the app, downloads the newest image of each tag in the file, such as of `nginx:alpine`. The app runs on meanwhile. Then the services that got a newer image start again, and no others. If one image cannot be downloaded, nothing changes.

The panel shows which image each service runs, by its digest, and when it was made.

> **Before you update**, choose **Back up now** in the project's **Backups** section. A new version can change an app's data for good, such as a database's files, and the way back is to [put the volumes back](backups.md#putting-something-back). A tag that names a major version, such as `postgres:16`, never moves to the next one; `latest` does.

- An image named by its digest (`nginx@sha256:…`) always stays the same. Change the file for a newer one.
- Two apps of a project that name the same image are updated apart.
- Images that no app of the project runs any more are removed from the server.

## Logs

**Logs**, on a service, shows the last 200 lines of what its container wrote on its standard output and error, with the server's notes on its starts and stops. What went wrong before the container ran, such as a folder that is a link, is there too. **Fetch again** reads the newest lines.

The server's journal keeps the lines, as long as its size allows, also from before a restart or a change. Whoever can see the app can read them, so an app should not write its secrets there.

## Ports

The file's ports on the server's side (the `8080` of `8080:80`) are not opened, so two apps cannot want the same one. Innkeeper gives each port of a service one on the server's loopback, from 20000 to 29999, which stays the same while the file has that port. Only the project itself, the edge and the administrator can connect to it, and nobody from outside the server. If another project's program takes the port while the app does not run, the server ends that program and gives the port back within half a minute, as it does for [web apps](processes.md). [Sites lead to it](#domains-and-https).

## Data

- **Named volumes** keep an app's data over restarts and updates. They are backed up each night, and can be [put back or downloaded](backups.md#putting-something-back). They are in `/home/.innkeeper/containers/<project>`, with the project's images, where the project's own programs cannot reach them.
- **Files and folders** such as `./config` are in `~/containers/<app>/`, in the project's home, where the file manager and SFTP reach them.

**Remove it** also removes the sites that the app serves. It asks whether the data in the volumes goes too, and shows how much they hold. Kept volumes are there again for an app of the same name in the project. The folder in the home stays either way. Removing the project removes everything.

## Registry logins

Private images need a login for their registry, such as `ghcr.io`: its name, a user name, and a password or, better, an access token that may only read. Enter it on the tab **Apps**, at **Images that are not public**. It is sealed, never shown again, and used for all the project's apps. Docker Hub (`docker.io`) also allows more downloads with a login.

## What keeps containers apart

A container runs other people's code, so Innkeeper assumes the worst of it ([threat note](../security/threat-note-containers.md)):

- **It has no rights over the server.** Its root is the project's user, inside a user namespace, without new privileges.
- **It sees its image, its volumes and the folders that the file gives it**, not the project's home, other projects or the server's own files.
- **The project's sites do not see it.** PHP, SSH and web apps reach a container's data only through its port, so a hole in a site is not a hole in the project's containers.

What it does not do:

- **It does not judge images.** Use those of makers you know, and [update them](#updating-images).
- **It does not keep a project's apps apart from each other.** Put apps that must not trust each other in projects of their own.
- **It does not limit what containers send out**, nor how much disk they use. An image or a volume can fill the server's disk; look at the sizes that **Remove it** shows, and at the server's free space.

## For administrators

- **Memory**: containers count towards the project's limits, with Podman's own programs, health checks and downloads. An nginx and a small PostgreSQL with a health check took 50 to 90 MiB in our tests; most apps' own documentation says what they need. When a project reaches its limit, the kernel ends one of its programs, so set the limit before you add an app.
- **Units**: each service is `innkeeper-ctr-<project>-<app>.<service>.service`, and `innkeeper-ctr-<project>.service` holds the network that a project's containers share. `systemctl status` and `journalctl -u` work with them. Do not start or change containers with `podman` yourself: the agent does not know of it, and undoes it.
- **On the disk**: `/home/.innkeeper/containers/<project>` has the images and volumes, `/etc/innkeeper/container-apps` what the agent wrote, secrets included, for root only.
- **Podman** comes from the distribution, and is updated with the server's packages. Running containers go on with the version that started them.
- The ports' guard is the same as for [web apps](processes.md#for-administrators).

## Audit log

Creating, changing, starting, stopping, restarting and removing an app is recorded, and updating its images. A new or changed app is recorded with its services and images, and the names of the variables that changed, never their values. So is setting and removing a registry login, without its password.
