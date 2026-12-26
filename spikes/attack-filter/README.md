# Spike: a filter for attacks

What does [Coraza](https://coraza.io) cost with the rules of the [OWASP Core Rule Set](https://coreruleset.org), and what does it refuse? The results are in [ADR-0040](../../docs/adr/0040-rules-for-sites-and-a-filter-for-attacks.md#what-the-measurement-showed).

```bash
go test -v
```

It shows the rules a page, a picture, a comment, a saved article, an upload and an attack, and says how long each took one processor, and whether it would be refused. `TestSizes` does so for forms of several lengths, and `TestHeads` for single headers.

`TestAttacks` counts how many of the attacks in the rules' own tests are refused, at the first level and at the strictest.

What Innkeeper has now is `internal/filter`, which does it in another way: it looks at headers once, and at the beginning of a body. Its own numbers:

```bash
go test -run xxx -bench . ./internal/filter
```
