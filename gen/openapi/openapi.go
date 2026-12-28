// SPDX-License-Identifier: Apache-2.0

// Package openapi has the description of what programs of others can call (ADR-0057). It is made of
// the contract by "make generate".
package openapi

import _ "embed"

// Document is an OpenAPI 3.1 document, in JSON.
//
//go:embed innkeeper.json
var Document []byte
