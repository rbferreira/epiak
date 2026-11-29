// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command checksize fails when a binary is larger than the limit set by ADR-0004.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	limitMB := flag.Float64("max-mb", 40, "largest allowed size, in megabytes (10^6 bytes)")
	flag.Parse()
	failed := false
	for _, path := range flag.Args() {
		over, size, err := tooBig(path, *limitMB)
		if err != nil {
			fmt.Fprintln(os.Stderr, "checksize:", err)
			os.Exit(2)
		}
		fmt.Printf("%s: %.1f MB (limit %.0f MB)\n", path, float64(size)/1e6, *limitMB)
		if over {
			fmt.Fprintf(os.Stderr, "%s: larger than %.0f MB\n", path, *limitMB)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func tooBig(path string, limitMB float64) (bool, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, 0, err
	}
	return float64(info.Size()) > limitMB*1e6, info.Size(), nil
}
