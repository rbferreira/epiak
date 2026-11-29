// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package secrets

import "os"

// checkPermissions does nothing where Unix permission bits do not apply.
func checkPermissions(*os.File) error { return nil }
