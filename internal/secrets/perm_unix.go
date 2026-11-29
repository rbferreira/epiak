// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package secrets

import (
	"fmt"
	"os"
)

// checkPermissions refuses a key file that group or others can read or write.
func checkPermissions(f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("secrets: key file: %w", err)
	}
	if st.Mode().Perm()&0o066 != 0 {
		return fmt.Errorf("secrets: key file %s has mode %v; it must be readable by its owner only (chmod 600)",
			f.Name(), st.Mode().Perm())
	}
	return nil
}
