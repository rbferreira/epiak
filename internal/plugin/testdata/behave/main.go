// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command behave is a test fixture: one plugin that misbehaves in the way its "mode" setting asks.
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	pk "github.com/rbferreira/epiak/pluginkit"
)

func init() {
	pk.Register(pk.Plugin{Describe: describe, Discover: discover})
}

func main() {}

func describe() pk.Description {
	return pk.Description{
		Name: "behave", Version: "1.0.0", Title: "Test behaviour",
		Settings: []pk.Setting{
			{Key: "mode", Type: pk.TypeString, Label: "Mode"},
			{Key: "url", Type: pk.TypeURL, Label: "URL"},
			{Key: "token", Type: pk.TypeSecret, Label: "Token"},
		},
		Hosts: []string{"url"},
	}
}

func discover(s pk.Settings) ([]pk.Object, error) {
	one := func(name string, labels map[string]string) []pk.Object {
		return []pk.Object{{ID: "a", Kind: pk.KindNode, Name: name, State: pk.StateUp, Labels: labels}}
	}
	switch s.String("mode") {
	case "hog":
		var keep [][]byte
		for {
			b := make([]byte, 1<<20)
			for i := range b {
				b[i] = 1
			}
			keep = append(keep, b)
		}
	case "spin":
		n := 0
		for {
			n++
		}
	case "http":
		resp, err := pk.Get(s.String("url"), nil)
		if err != nil {
			return nil, err
		}
		return one("status-"+strconv.Itoa(resp.Status), map[string]string{"bytes": strconv.Itoa(len(resp.Body))}), nil
	case "http-swallow":
		_, _ = pk.Get(s.String("url"), nil) // ignores the error: the host still fails the call
		return one("swallowed", nil), nil
	case "chatter":
		for i := 0; i < 4000; i++ {
			fmt.Fprintln(os.Stderr, strings.Repeat("x", 100))
			pk.Infof("%s", strings.Repeat("y", 100))
		}
		return one("chatty", nil), nil
	case "env":
		_, err := os.ReadFile("/etc/passwd")
		return one("env", map[string]string{
			"environ": strconv.Itoa(len(os.Environ())),
			"args":    strconv.Itoa(len(os.Args)),
			"file":    strconv.FormatBool(err == nil),
		}), nil
	case "token":
		return one("token", map[string]string{"token": s.String("token")}), nil
	case "panic":
		panic("boom")
	case "error":
		return nil, pk.Errorf("unauthorized", "the token was refused")
	}
	return one("ok", nil), nil
}
