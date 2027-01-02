# Advice

Innkeeper knows a lot that nobody looks at: a site on a PHP that gets no more fixes, SSH that lets anybody guess passwords, a server that waits for a restart. The page **Security → Advice** in the console says what is not right, why that matters, and what to do. Beside it stands **what is as it should be**: what Innkeeper looked at, and found nothing wrong with. What it could not look at, such as a DNS that did not answer, is on neither side. Each project has its own list on its page **Security**, which its people see too. The design is in [ADR-0041](../adr/0041-harmful-files-and-advice.md#advice).

It is not the same as an [alert](monitoring.md#alerts). An alert says that something broke. Advice says what may break.

- **Now**: somebody can use it today.
- **Soon**: do it this week.
- **Better**: nothing is wrong, and it could be better.

Where you have set up [an AI](assistant.md#advice-in-order), it can put the list in order, and say what hangs together.

The button of an entry leads to where you settle it. If there are many, choose above the list what they are about: Innkeeper itself, servers, or projects.

**Not for us…** takes an entry off the list for everybody, for a year or until it gets worse. Write down why, for whoever asks next year. What was put away stands beside the list, and **On the list again** brings it back.

## What it looks at

| About | |
|---|---|
| **Innkeeper** | An update that waits; where backups go, and whether somebody has the recovery kit; whether alerts reach anybody; staff with a single passkey |
| **Each server** | Passwords for SSH; the firewall; updates of the system; a restart that waits; disk limits, once there are customers |
| **Each project** | [Harmful files](harmful-files.md); updates of WordPress, plugins and themes, and plugins that WordPress.org took away; versions of PHP that get no more fixes; the nightly backup; domains with mail that do not say what to do with fakes (DMARC) |

## In a project

A project's page **Security** has all of it in one list: what is as it should be, such as certificates that renew by themselves, and what is not. Beside an entry is the button that settles it, and **More** has the reason, and **Not for us**. What was put away is at the end of the page.

Next to the list is **What keeps others out**, with switches for each site: the [filter for attacks](site-rules.md#the-filter-for-attacks), and the brake on wrong passwords in WordPress. The first one refuses attacks. To be only told of them, choose that on the site's own page.

Files that [look harmful](harmful-files.md) are above all of that.

## Good to know

The servers say once a day how it is with their updates. So an entry can stay for a day after you did what it says.

## Have the system install its updates

Updates that close a hole should not wait for somebody to think of them.

**Ubuntu** has a program for that, which most servers have from the beginning:

```bash
sudo apt install unattended-upgrades
```

```bash
sudo dpkg-reconfigure -plow unattended-upgrades
```

**AlmaLinux**:

```bash
sudo dnf install dnf-automatic
```

```bash
sudo systemctl enable --now dnf-automatic-install.timer
```

An update of the kernel takes effect with the next restart. The advice says when one waits.

## Have SSH take keys only

First see that you can sign in with a key. Leave the session open, and try it from a second window. Then:

```bash
printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\n' | sudo tee /etc/ssh/sshd_config.d/10-keys.conf
```

```bash
sudo systemctl restart ssh || sudo systemctl restart sshd
```

Projects never sign in with a password, whatever is set here ([ADR-0024](../adr/0024-ssh-files-and-terminal.md)).
