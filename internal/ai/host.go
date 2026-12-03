// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

// HostInvestigation is the model feature of spec 104: the AI looks around a host over SSH, one
// command at a time, and says what is wrong. It is not in Features: its switch has a screen of its
// own (Settings › AI › Access to hosts), with what it sends and to whom. The model only proposes;
// Epiak's classification (internal/hostcmd) decides what runs.
//
// The feature has no instructions of its own here: what the model is told, and the shape of its
// answer, come from the agent plugin that is on, with every question it asks (spec 109, ADR-0022).
const HostInvestigation = "host_investigation"
