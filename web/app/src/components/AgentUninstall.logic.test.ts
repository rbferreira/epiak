// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { MANUAL_UNINSTALL, removeMode } from "./AgentUninstall.logic";

describe("removeMode", () => {
  it("asks a connected agent that announces the feature", () => {
    expect(removeMode({ connected: true, can_uninstall: true })).toBe("uninstall");
  });
  it("offers only the manual command and revoke for an agent that is too old", () => {
    expect(removeMode({ connected: true, can_uninstall: false })).toBe("too_old");
  });
  it("treats an offline agent as one that cannot be asked", () => {
    expect(removeMode({ connected: false, can_uninstall: true })).toBe("offline");
    expect(removeMode({ connected: false, can_uninstall: false })).toBe("offline");
  });
});

describe("MANUAL_UNINSTALL", () => {
  it("is the documented one-line uninstall, which keeps actions.d", () => {
    expect(MANUAL_UNINSTALL).toContain("systemctl disable --now epiak-agent");
    expect(MANUAL_UNINSTALL).toContain("/etc/systemd/system/epiak-agent.service; systemctl daemon-reload");
    expect(MANUAL_UNINSTALL).not.toContain("actions.d");
  });
});
