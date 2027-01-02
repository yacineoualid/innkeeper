# Lists that Innkeeper loads

This branch is made by [a workflow](https://github.com/yacineoualid/innkeeper/blob/main/.github/workflows/holes.yml), every three hours. It has one commit, and nobody writes to it by hand.

| File | What it is |
|---|---|
| `holes.json.gz` | The known holes in WordPress, its plugins and its themes ([ADR-0089](https://github.com/yacineoualid/innkeeper/blob/main/docs/adr/0089-known-holes-in-wordpress.md)) |
| `holes.json.gz.sigstore.json` | The signature of that workflow. Innkeeper uses no list without it |
| `names.json.gz` | The names of the plugins and themes of WordPress.org, which the workflow needs the next time. Nobody else loads them |

Check it yourself:

```bash
cosign verify-blob holes.json.gz --bundle holes.json.gz.sigstore.json \
  --certificate-identity https://github.com/yacineoualid/innkeeper/.github/workflows/holes.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Whose it is

The holes are from the [CVE List](https://github.com/CVEProject/cvelistV5) of the CVE Program, sorted and shortened. The firms and people who found them entered them there.

> CVE Usage: MITRE hereby grants you a perpetual, worldwide, non-exclusive, no-charge, royalty-free, irrevocable copyright license to reproduce, prepare derivative works of, publicly display, publicly perform, sublicense, and distribute Common Vulnerabilities and Exposures (CVE®). Any copy you make for such purposes is authorized provided that you reproduce MITRE's copyright designation and this license in any such copy.

Copyright © 1999–2027, The MITRE Corporation. CVE and the CVE logo are registered trademarks of The MITRE Corporation. All of it is provided as is, without any warranty ([terms of use](https://www.cve.org/Legal/TermsOfUse)).
