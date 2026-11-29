// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

import "errors"

// reexec is only supported on Linux (ADR-0008, ADR-0002); elsewhere the service manager restarts.
func reexec() error { return errors.New("restart: start Epiak again to apply the restore") }
