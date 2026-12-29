# Licensing

Innkeeper uses two licences.

| Part | Licence | Why |
|---|---|---|
| Server components: control plane, node agent, edge, gateway, CLI, web apps, role configurations, first-party plugins | **GNU Affero General Public License v3.0** ([LICENSE](LICENSE)) | Anyone who runs a modified Innkeeper as a service must share their changes |
| SDKs, the plugin API, API contracts (`api/`), the app catalogue (`catalog/`), programs to copy (`examples/`), modules for other programs (`integrations/`) and the design system packages | **Apache License 2.0** (a `LICENSE` file in each of those folders) | Anyone, including commercial vendors, can build plugins, integrations and themes without the AGPL applying to their code |
| The fonts in `internal/pdf/fonts/` (Noto Sans, which others made) | **SIL Open Font License 1.1** ([OFL.txt](internal/pdf/fonts/OFL.txt)) | The papers of bills have them inside |
| Brand assets (`brand/`, and the copies in `web/app/public/` and `web/app/src/assets/`) | All rights reserved | The name and logo identify the official project; see the [brand kit](brand/README.md) for the usage rules |

Each source file starts with an SPDX header, for example `// SPDX-License-Identifier: AGPL-3.0-only`.

## Contributions and a future commercial edition

The project is funded by donations for now, and a commercial edition is planned later. To offer a commercial licence alongside the AGPL, the project must hold the necessary rights to every contribution. Before the first outside contribution is merged, contributors will be asked to sign a **Contributor License Agreement** (CLA) that grants the project those rights, while contributors keep their copyright.
