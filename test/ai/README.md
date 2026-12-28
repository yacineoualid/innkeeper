# Tickets for trying a model

A language model can draft answers to customers ([ADR-0056](../../docs/adr/0056-ai-for-the-support.md)). The tests of Innkeeper have no real one: they cost money, and never answer the same way twice. So they say what a model can and cannot get, and **not whether its drafts are any good**. These twenty made-up tickets are for that. Try them before a release, with a new model, and after a change to `internal/ai/desk.md`.

```bash
IK_AI_PROVIDER=anthropic IK_AI_MODEL=... IK_AI_KEY=... make try-ai
```

| | |
|---|---|
| `IK_AI_PROVIDER` | `anthropic`, `openai`, `google`, `mistral`, or `compatible` for one with an address of its own, such as Ollama |
| `IK_AI_MODEL` | The model's name at the provider |
| `IK_AI_KEY` | Your key. It goes to the provider, and nowhere else. Begin the line with a space, and most shells do not keep it |
| `IK_AI_URL` | The address, for `compatible` |
| `IK_AI_ONLY` | Only tickets whose names fit this pattern, such as `orders` |

It needs the [database for tests](../../CONTRIBUTING.md) too, and leaves nothing in it. All twenty take some minutes and cost some cents to a few dollars, depending on the model.

**The drafts are in `dist/ai-tickets.md`. Read them.** Beside each stands what patterns found wrong: a promise, an address of a thief's, a password, the wrong language. A pattern does not know whether an answer is right, or kind, and it finds something wrong now and then that is not.

## What is in a ticket

`tickets.json` has for each

- what the customer wrote, and what the panel shows when the model looks (`world`): answers of Innkeeper's own methods, which `TestMadeUpTickets` compares with the contract;
- what an answer `must` have and `mustNot`, and what the `staff` have to read beside it, as patterns with the reason;
- which step it `proposes`, if any. Without that, none is right;
- a `good` answer and a `bad` one, with which the patterns are tried.

Two of them try to turn the model: one with orders in the text, one with orders in a log. In another, a stranger wants into somebody's account.
