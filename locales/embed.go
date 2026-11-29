// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package locales embeds the translation catalogs, one JSON file per language (Principle IX).
// Adding a language is adding a file here.
package locales

import "embed"

// FS holds every <language>.json catalog.
//
//go:embed *.json
var FS embed.FS
