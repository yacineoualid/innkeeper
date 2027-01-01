# FTP

Innkeeper speaks FTP, always with encryption, for people who bring programs with a saved password, and for cameras and shop systems that know nothing else ([ADR-0062](../adr/0062-ftp.md)). It is off until you turn it on. [SFTP](ssh-and-files.md) is always there and safer: use it where a program can. What could go wrong, and how Innkeeper meets it, is in the [threat note on FTP](../security/threat-note-ftp.md).

## Turn it on

On **Servers**, open the server, and turn on **Let projects have FTP accounts**. The server needs a host name, such as `host1.example.com`: programs connect to it.

- The ports **21**, **990** and **30000 to 30099** are opened in [Innkeeper's firewall](firewall.md). If your provider has a firewall of its own, open them there, too. Without the last ones, programs sign in, and then every list and every file fails.
- The server gets a certificate for its name, as for mail. Until it has one, programs warn of the server, and its page says so.
- Turned off again, the ports close and everybody is disconnected. The accounts stay.

## Accounts

They are in a project's section **Files**, under **Other ways in → With a program (FTP)**. Whoever manages the project adds them, with **Let another program in**. **Change** beside one has all that can be changed of it.

- **Name**: the login is `NAME@PROJECT`, such as `designer@bakery`.
- **What it sees**: all files of the project, the folder of a site, or another folder, which is made if it is not there. That folder is `/` for the program.
- **Only read**: it can download, and change nothing.
- **Password**: Innkeeper makes one and shows it once. If it is lost, make another one.

A project has at most 50. The list says on which day each was last used.

> **A folder is not a border between people who do not trust each other.** Whoever can change the files of a site can put a program there, and that can read all of the project. Give strangers a project of their own.

**Connected now** shows who is there, from where, and what they upload or download. **End** ends a connection. The program can sign in again, so change the password first if it should not.

## Set up a program

| | |
|---|---|
| Server | The server's name, as the section shows it |
| Port | 21 |
| Encryption | *Require explicit FTP over TLS*. Port 990 is for programs that only know *implicit* |
| Transfer mode | Passive |
| User name | The whole login, such as `designer@bakery` |

- **FileZilla**: *Site Manager*, *New site*, protocol *FTP*, encryption *Require explicit FTP over TLS*.
- **WinSCP**: protocol *FTP*, encryption *TLS/SSL Explicit encryption*.
- **lftp**: `lftp -e 'set ftp:ssl-force yes' -u designer@bakery host1.example.com`
- **curl**: `curl --ssl-reqd -u designer@bakery -T photo.jpg ftp://host1.example.com/`

Without encryption, the server answers `421 TLS is required` before it asks for a password. A device that cannot encrypt cannot connect.

## From another server

The FTP accounts of a cPanel archive [come along](moving-here.md), with their folders, and with their passwords where the old server kept these as SHA-512, SHA-256 or bcrypt. The account's own login comes along, too, and sees all files. Programs need the new server's name, or a name that leads to it, such as `ftp.example.com`. With such a name, they ask once whether to trust the certificate.

## When something does not work

| What you see | What it is |
|---|---|
| `421 TLS is required` | The program does not encrypt. Choose *explicit FTP over TLS* |
| It signs in, and then the list of files takes for ever | The ports 30000 to 30099 are closed, mostly by a firewall of the provider |
| `530 … the login or the password is wrong` | The user name is the whole login, with `@` and the project's name |
| `530 … the project is suspended` | It is. Its files stay |
| Suddenly no connection at all | The address may be banned, after 30 wrong passwords in ten minutes. See [Guard](guard.md) |
| Files with odd names are missing | Names with line breaks or other control characters are not listed. The file manager shows them |

## On the server

`ik-ftp` runs as the user `innkeeper-ftp`, without rights, and starts with the first connection. For each program that is signed in, OpenSSH's `sftp-server` runs as the project's user, in its cage.

```bash
systemctl status innkeeper-ftp.socket innkeeper-ftp.service
```

Who signed in, from where, and which files they uploaded, renamed or deleted:

```bash
journalctl -u innkeeper-ftp
```

- 200 connections for each server, 20 for each project, and 10 for each address that has not signed in.
- One minute to sign in, and 15 minutes without a command.
- It is TLS 1.2 and not 1.3: with 1.3, some programs lose the ends of files that they upload.
- It is there over IPv4. Programs that try IPv6 first go on with IPv4 by themselves.
- *ASCII* mode changes nothing. Files arrive as they are.
- `SITE CHMOD` works. Links cannot be made, and commands cannot be run.
