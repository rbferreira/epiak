// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package docs carries the user guide inside the binary (spec 112): go:embed cannot reach a
// parent folder, so the Markdown is embedded from the folder it lives in.
package docs

import "embed"

// Guide is docs/guide: the pages in English at its root and in Brazilian Portuguese under pt-BR.
//
//go:embed guide/*.md guide/pt-BR/*.md
var Guide embed.FS
