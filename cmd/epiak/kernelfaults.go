// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/kfault"
)

// kernelFaults is the API's view of the kernel faults a person accepted as known (spec 121): a
// change is followed by an evaluation of the thresholds, so the incident it closes, or the one it
// lets open again, is there when the request returns.
type kernelFaults struct {
	finder   *kfault.Finder
	clock    clock.Clock
	evaluate func(context.Context)
}

func (k *kernelFaults) State(ctx context.Context, host, flag string) (kfault.State, error) {
	return k.finder.State(ctx, host, flag)
}

func (k *kernelFaults) Accept(ctx context.Context, host, flag, by string) (kfault.Accept, error) {
	a, err := k.finder.Accept(ctx, host, flag, by, k.clock.Now())
	if err == nil {
		k.evaluate(ctx)
	}
	return a, err
}

func (k *kernelFaults) Remove(ctx context.Context, host, flag string) (bool, error) {
	had, err := k.finder.Remove(ctx, host, flag)
	if err == nil && had {
		k.evaluate(ctx)
	}
	return had, err
}

// acceptedFaults is the evaluator's question: who accepted the kernel fault a series of the Linux
// package's kernel_fault threshold flags.
func acceptedFaults(f *kfault.Finder) func(context.Context) (func(pkg, name, host string, labels map[string]string) (string, bool), error) {
	return func(ctx context.Context) (func(pkg, name, host string, labels map[string]string) (string, bool), error) {
		quiet, err := f.Quiet(ctx)
		if err != nil {
			return nil, err
		}
		return func(pkg, name, host string, labels map[string]string) (string, bool) {
			if pkg != "linux" || name != "kernel_fault" {
				return "", false
			}
			return quiet(host, labels["flag"])
		}, nil
	}
}
