# Threat note: AI for the one who runs the server

**Date**: 2026-12-26. **Covers**: the page Ask, the explained advice, what goes to a provider of language models, its key, and the budget ([ADR-0042](../adr/0042-ai-for-the-one-who-runs-the-server.md)).

A model does what texts tell it, and most texts here are written by strangers: requests in a log, names of files, messages of other servers. So we count on it that sooner or later it does what a stranger wants. What it *can* do is what has to hold, and not what it is told.

## A stranger's text gives the model orders

| Threat | Mitigation | Test |
|---|---|---|
| It has the model change or delete something | A tool is a method of Innkeeper's API that changes nothing, which the contract says of each method. Nothing else can become a tool: the control plane does not start then. A tool that the model makes up is refused | `TestLooks`, `TestAsk`; browser test: a log orders `remove_project` |
| It has the model read what it should not | Each look is a call with the session of whoever asks, through the same check as a click. There is no tool for files, mail, databases' contents, settings, SSH keys or terminals | `TestInside`, `TestLooks` |
| It has the model carry something out, in a link or a picture that the browser fetches | An answer is text. Links and pictures become words, and HTML is shown as it was written. The page may load nothing from elsewhere anyway (CSP) | `markdown.test.ts`, `Ask.test.tsx`; browser test |
| It has the model carry something out in a name that is looked up | No tool takes a name or an address that Innkeeper then asks somebody outside about | Review of `looks.go` |
| It has the model tell a lie, or advise something harmful | The model is told what texts from logs are. The page shows what it looked at, says that it can be wrong, and has a word at each command. It cannot run one | – (accepted) |
| It makes the model go on for ever, at the owner's cost | 8 rounds, 20 looks, 6 minutes, two questions of a person at once, and the budget | `TestAskLimits`, `TestBudget` |
| It changes the advice | The answer has a fixed form with numbers of entries. Others are dropped, forgotten ones are added. Titles, grades and what to do are ours | `TestExplainAdvice`; browser test |

## What leaves the server

| Threat | Mitigation | Test |
|---|---|---|
| A password or key in a log goes to the provider | All requests go through one function, which takes out what looks like a secret. The provider's own key is taken out as such | `TestSecrets`, `TestWhatLeaves`; browser test: the made-up provider looks at all that it got |
| A secret that looks like an ordinary word goes along | It does. Tools show no files or settings, where most of them are. The values of an app's environment are left out whole | – (accepted, and in the guide) |
| Visitors are known to the provider | Email and public IP addresses get other names, unless the owner turns that off, with a passkey | `TestPeople`; browser test |
| Nobody knows what was sent | All of it is kept for 90 days, with who asked, for whoever may read the audit log | `TestWhatLeaves`; `assistant.sh assistant-kept` |
| What is kept becomes a treasure of its own | It is what went out, with secrets and people taken out | `assistant-kept` |

## The provider, and its key

| Threat | Mitigation | Test |
|---|---|---|
| Somebody with the right to change settings reads the key, or has it sent to a server of theirs | It is encrypted, and never shown. It is forgotten when another provider or address is chosen, and is not sent along when an answer leads elsewhere | `TestAIKeyStaysWithItsProvider`, `TestChatStops` |
| They choose a provider of theirs, which then gets to see everything | The model has to be chosen again for it, which needs a passkey used in the last ten minutes, and is in the audit log | `TestSettings` |
| Somebody on the way reads or changes what is sent | HTTPS with the certificate checked. Without HTTPS, only private addresses can be reached, whatever a name leads to | `TestBase` |
| The provider answers with something odd | An answer is 8 MB at most, and lines 1 MB. What cannot be read ends the question. It is a stranger's text like any other | `TestChatStops`, `TestClaudeStops` |

## Money

| Threat | Mitigation | Test |
|---|---|---|
| Many questions at once spend more than the budget | What a request can cost is put aside in the database before it goes out, one after the other | `TestBudget` |
| A request that breaks off is not counted | It is counted with what is known, and reckoned on the high side. After a crash, what was put aside stays spent | `TestBudget`, `TestHowItEnds` |
| Somebody finds a session and asks and asks | Up to the budget. Raising it needs a passkey | `TestSettings` |
