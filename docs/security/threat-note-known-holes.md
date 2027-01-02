# Threat note: known holes in WordPress

**Scope**: the list of known holes, how it is made and how it gets to an installation ([ADR-0089](../adr/0089-known-holes-in-wordpress.md)). And the comparison with the sites, and who hears what came of it.

Somebody who can change the list can do two things. They can hide a hole, so that nobody hears of it. Or they can make one up, so that people turn a plugin off, or update when they would not. They cannot have a server install something of theirs: an update comes from WordPress.org or the plugin's makers, as ever.

| Threat | What we do | How it is tested |
|---|---|---|
| Somebody on the way, or at the place where the list lies, puts another one there | It is signed by our workflow, as releases are. An installation uses none without that signature: it checks it before it unpacks anything | `TestCheckHoles`, `TestKeeper` |
| Somebody who can write to the repository signs a list of their own, on a branch | Only the workflow as it is in `main` counts, by its name and its branch. `main` takes changes by pull request only | `TestCheckHoles`: a branch, a longer name, another workflow, another repository |
| Whoever makes the list makes a release, too | The two have names of their own, and neither counts for the other | `TestCheckHoles` |
| An old list is given out again, in which a hole is missing | One that is older than the one that is there is not taken. After three days without a newer one, the console says that the list is old | `TestKeeper` |
| The list unpacks to more than the memory has | At most 16 MB are loaded, and at most 128 MB unpacked. The real one has 0.6 and 3 | `TestRead` |
| An entry of the CVE list has something in it for us to run or to show | The maker takes numbers, versions of a strict form, and words of its own for what a hole does. Of the text of others, only the plugin's title gets into the list, for comparing. It is shown nowhere | `TestRanges`, `TestMake` |
| One entry that cannot be read stops all others | It is left out and counted. A list with a tenth fewer holes than the last one is not published | `TestMake`; `compare` in the maker |
| The code that reads what others wrote gets hold of the signature | It runs in a job of its own, which can write nowhere and sign nothing. The job that signs runs no code of the project, as with releases | The workflow `holes.yml` |
| Somebody learns from the questions which plugins a host has | Each installation loads the whole list. The question has nothing in it but its address | `TestKeeper` looks at what is sent |
| A hole is given to the wrong plugin, and people turn off one that is fine | The folder's name counts, from the entry itself, its links or WordPress.org. A title alone counts only for what is not at WordPress.org. Holes of paid editions are told apart by their versions | `TestIn`, `TestMake`; on 2027-01-02, the 2,000 most used plugins in their newest version: 24 with a hole, and each says that it goes up to exactly that version |
| The code of a site runs to find out what it has | The nightly look reads files, and runs nothing. Only when somebody opens the page of a WordPress does its own code run, as before, in the project's cage | – ([files](threat-note-files.md), [app catalogue](threat-note-app-catalogue.md)) |
| A plugin says something of itself that gets into an email or the log as more than a name | Titles and versions are one line, without signs that steer, and short. Emails are plain text | `TestTidy` |
| A site lies about its versions, so that nobody hears of a hole | It can, once somebody has broken in. It harms only itself, and the nightly look reads the files again | – (accepted) |
| Somebody reads which holes the site of somebody else has | They are on the page of the site, and in what needs somebody, for those who may see or settle that. The host sees all, a reseller their customers' | `TestHoles` (needs); `TestStrangers` with the whole contract |
| People get so many emails that they read none | One for each hole that anybody can use, once, for all sites of a customer together. One a week for others that stay open | `TestHoles` (hosting) |
| Closing holes by itself breaks a site while nobody looks | Nobody has it who did not turn it on, or whose host did not. Only the part with the hole is updated. It is tried on a copy first, and the site goes back if it does not work ([copies](threat-note-copies.md#updates-that-are-tried)) | `TestCloseHoles` |
| A forged list has sites update all the time | It is signed. And an update only brings what WordPress.org or the plugin's makers offer anyway. Each site is looked at once in 50 minutes at most, and a version that made it worse is not tried again | `TestCheckHoles`, `TestCloseHoles` |
| One project keeps the server busy for all others | On each server, one site is tried after the other, whoever asks | `TestManyWordPresses` |
| Turning a plugin off is used to take protection away, such as a plugin that guards the sign-in | Only those who may manage the site can, as in WordPress itself. It is in the log | `TestWordPressServiceAccessRules` |

## What is left

- **A report of the night says when it was read**, and an older one never takes the place of a newer look.

- **The CVE list says what somebody entered.** A wrong version there is a wrong one here. Who makes a plugin can have an entry corrected.
- **Half a day passes** in the middle from the day that a hole is told until it is in the list. Some are used within hours.
- **About one in twelve is known by its title only**, and most of these are paid plugins. If the installed one calls itself something else, nobody is told.
- **Entries without versions are left out**: some 1,600, most of them old.
