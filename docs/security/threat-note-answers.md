# Threat note: help pages, news and the status page

**Date**: 2026-12-28. **Covers**: what a host writes for many at once, and the status page with its copy in a bucket at another provider ([ADR-0055](../adr/0055-answers-before-the-question.md); `internal/answers`, `internal/statuspage`, `internal/bucket`, `web/app/src/components/answers`, `web/app/src/shop`). How monitoring finds faults is in the [note about monitoring](threat-note-monitoring.md), and what stands in tickets in the [note about the support desk](threat-note-support.md).

## Assets

- **The host's word.** What stands on these pages, people believe: where to sign in, whom to pay, whether their email is safe.
- **The panel's address.** Public pages are on it, beside the panel in which people are signed in.
- **What the host knows and visitors do not**: host names, what exactly is wrong, which customers are on which server.
- **The backups**, if they are in a bucket at the same provider.
- **The key** of the bucket with the status page.
- **The control plane on a bad day**: when something does not work, everybody comes at once.

Who attacks: somebody who wants to speak with the host's voice, somebody who looks for a weak server, somebody of the staff with little power who wants more, whoever finds the bucket's key, and chance: a wrong alarm, a copy that nobody keeps up to date.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A page or news runs a program in the browser of somebody who is signed in | What the staff write is text with a few marks. Our own code makes the page of it, and never HTML that somebody wrote. A link leads to a web address, an email address or a page of ours, and cannot be a program | `markdown.test.ts`, `HelpPages.test.tsx`, `NewsPage.test.tsx` |
| The status page runs one | The staff's words are escaped. The page's own rules let the browser run one script and use one style, both by their hash, and ask for nothing but the files beside it. The rules are in the page, too, as a bucket sends none. The host's colour becomes part of the style only as a colour that we worked out from it | `TestHTML`, `TestHostsColour`, `answers.sh answers-attacks` |
| A picture hides something, or is a program | Pictures are read and drawn anew, so nothing of the file is left. They are served as pictures, with rules that run nothing | `TestPictures` |
| Somebody reads drafts, or pages for customers | The query leaves them out, also in the search, and for pictures that are on no page that they may read | `TestPages`, `TestSearch`, `TestPictures` |
| Search engines list what is for customers | They ask as strangers, and get nothing of those pages | `TestPages` |
| What people look for tells something about them | Nobody writes it down. Whether a page helped is counted without who said so | `TestPages` |
| One person says a thousand times that a page does not help | Ten at once from one address, and then one in ten minutes | `TestPages` |
| Customers get advertising in the host's name | By email goes only what is for those on one server, and whoever sends it says that there is no advertising in it. It goes once | `TestNewsIsRight`, `TestNewsByEmail` |
| The status page tells an attacker what to attack | It has no host names. It says what visitors notice, and never which program does not run, how full a disk is, one customer's site, or that the filter for attacks is away | `TestStatusByItself`, `TestStatusFiles` |
| All is well there while sites are away, or the other way round | What monitoring finds stands there by itself, and ends by itself. The staff can say that it is a false alarm. If nobody has written for four minutes, the page says so and claims nothing any more | `TestStatusByItself`, `TestStatusJudged`, the browser test |
| Everybody asks at once, and the server that has trouble has more | The page is made once in five seconds at most, whoever asks. With a copy elsewhere, links lead there | `TestStatusForMany`, `answers.sh answers-attacks` |
| **Backups are where everybody can read** | The bucket with the status page is refused if backups go there, went there, or are in it from another Innkeeper. The bucket with the status page is refused as a place for backups. Backups are encrypted besides | `TestStatusPlaceRefused`, `TestRecoveryKit`, the browser test |
| The bucket's key is read | It is sealed, and never shown or written to a log. It is good for one bucket, if the host follows the guide. Only `https` with a valid certificate gets it | `TestStatusPlace`, `answers.sh answers-there` |
| The staff with little power have the page go elsewhere, or Innkeeper ask an address of theirs | Connecting a bucket is for those who may change the settings, and asks for the passkey again. An answer from there is shown as a number, or as the few words of a storage's error | `TestEveryMethodHasARule`, `answers.sh answers-attacks` |
| Innkeeper writes over somebody's website in that bucket | It looks first, also as a stranger, and refuses a bucket with an `index.html` that is not ours | `TestStatusPlaceRefused` |
| The copy is old, and people believe it | Innkeeper reads it back as a stranger each minute, and says what is wrong. After an hour the staff get an email, and links lead to the server again. If the host takes the page away, the copy goes, too | `TestStatusPlaceFails`, `TestStatusPlaceHidden` |
| A note from the last time is taken for one of today | It is shown only if it is newer than the server's last word, and only while that is silent. It is shown as text | the browser test |
| Who said what is not known afterwards | The audit log has what was published, changed, said, taken away and connected | `TestPages`, `TestStatusBySomebody`, `TestStatusPlace` |

## What stays, and for how long

What was wrong stays on the status page for 90 days, and is then deleted. Pages and news stay until somebody deletes them. There are no earlier versions. All of it is in the backups of Innkeeper itself.

## Known gaps (accepted for now)

- **Whoever has the bucket's key speaks with the host's voice**, and so does whoever gets into the account at that provider. Innkeeper writes all of the page anew each hour, and puts what was changed there right again. It does not notice that somebody changed it. So the key should be good for this bucket alone, and the account there have a second factor.
- **It looks from inside.** If nobody reaches the server because of its provider's network, the page at `/status/` says that all is well, to nobody. The copy hears from the server as long as that reaches the bucket.
- **The staff can write what is not true.** The audit log has who did, and there is no second person who has to agree.
- **None of the real providers of buckets was tried yet.**
