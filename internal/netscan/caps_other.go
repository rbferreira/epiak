// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package netscan

// raiseNetRaw has nothing to do where capabilities do not exist.
func raiseNetRaw() {}
