# Ask an AI

A language model can look at your servers and projects, and say what it finds: why a site is slow, what an alert means, where a message got stuck. You ask on the page **Ask** in the console. It is for owners and system administrators. The design is in [ADR-0042](../adr/0042-ai-for-the-one-who-runs-the-server.md).

Without a provider there is nothing of it, and nothing is sent before somebody clicks, but for what you turn on by yourself. How a model helps with your customers' tickets is in [Support](support.md#with-a-language-model).

## What it can do

- **It looks**, as you could: at servers and their numbers, alerts, advice, projects, sites, apps, databases, backups, logs, harmful files, mail that waits, DNS, the firewall, and the audit log. Beside the answer stands what it looked at, and what it got to see.
- **It changes nothing.** There is no way for it to. It says what to do, and you do it. For five small things it can give you a button: start an app or a container app anew, empty a page cache, make a backup now, and let an address in again that failed to sign in. Each loses nothing, and happens only when you click **Do it**.
- **It never sees** files, mail, what is in databases, settings, or the values of an app's environment.

It can be wrong, and sound sure of it. Look at what it looked at before you follow it, and read a command before you run it.

## Set it up

1. **Settings → Whose model is asked → Choose one…**: choose the provider, and enter its key. You get the key at the provider, where you also pay. Set a limit there too, if it has one.
2. **Choose a model…**, one line below. The list comes from the provider, with the newest first. Larger ones find more, and cost more.
3. **Copy its price** from the provider's page: two numbers, for a million tokens read and written. The budget counts with them. If the provider changes them, change them here.
4. **Set a budget** for a month. It is $10 at first.
5. **Try it.**

| Provider | What it takes |
|---|---|
| **Anthropic**, **OpenAI**, **Google**, **Mistral** | A key |
| **A machine of your own** | The address of Ollama, vLLM, LM Studio, or anything else that understands OpenAI's interface, such as `http://10.0.0.5:11434/v1`. Without HTTPS, only a private address will do. It costs nothing here, and nothing leaves your network |

A key goes only to the provider that it was entered for. With another provider or address, it is forgotten.

## What it costs

A question costs a few cents with a middle-sized model, and more if it has to look at much. Each question in a conversation sends all of it again, so begin a new one for something else.

Before each request, what it can cost at most is put aside. If that is more than is left of the budget, it is not sent, and the page says so. The budget begins anew with each month. A question ends by itself after 8 rounds, 20 looks or 6 minutes.

The bill is the provider's. Innkeeper reckons with the price that you entered, and a little on the high side.

## What leaves your server

What you ask, and what the model looks at, goes to the provider. Before that, on your server:

- **Secrets are taken out**: passwords, keys, tokens, cookies, and long random texts. They show as `[secret]`. This goes by how they look, so a password that looks like an ordinary word, in a place where nobody expects one, can slip through.
- **Email addresses and public IP addresses get other names**, such as `[address-1]`. In the answer that you read, they are what they were. You can turn that off in the settings.

Names of projects, domains and servers are sent as they are. If your visitors' data is in your logs, the provider processes it for you: with a provider outside your own network, this may belong in your privacy policy.

Read in the provider's terms how long it keeps what it gets, and whether it learns from it. Some of the newest models can only be used if it is kept for some weeks.

## Read what was sent

The page **Settings → What happened** has, below the log, all questions of the last 90 days: who asked, what it cost, and with **Read all of it** every word that went out and came back. Auditors can read that, too, but for what was about a ticket.

## Advice in order

On the page [Advice](advice.md), **Put it in order** has the model sort the list, and say what hangs together. It gets the list and the open alerts, and nothing else. It cannot add anything to the list, and what Innkeeper wrote stays as it was. The order is kept until the list changes.

## If it does not work

| It says | |
|---|---|
| *the provider does not accept the key* | Enter it again. Some keys are for one workspace or project only |
| *the provider wants to be paid first* | There is no credit left at the provider, or a limit that is set there is reached |
| *the provider lets no model answer that* | Logs of attacks can look like an attack. Ask without them, or try another model |
| *the provider could not be reached* | Your server has to reach the provider's address on port 443, or your own machine's |
| *this month's budget for AI is used up* | Raise it in the settings, or wait for the next month |
