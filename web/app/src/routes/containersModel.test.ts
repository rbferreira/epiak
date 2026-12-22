// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import type { TFunction } from "i18next";
import {
  actionsOf,
  COLLAPSE,
  containerLines,
  containerRule,
  facts,
  forgetTitle,
  groupByHost,
  headerOf,
  imageShort,
  labelOf,
  matches,
  needsSomeone,
  reasons,
  rowStateWord,
  sharedReasons,
  shown,
  sorted,
  span,
  stateAt,
  stateText,
  tally,
  usageByContainer,
  usageQueries,
  visible,
  type ContainerEvent,
  type ContainerInfo,
} from "./containersModel";

const base: ContainerInfo = {
  host: "web1",
  name: "web",
  image: "nginx:1.27",
  state: "running",
  restart_count: 0,
  expected: false,
  first_seen: "2026-11-01T00:00:00Z",
  last_seen: "2026-11-29T12:00:00Z",
  started_at: "2026-11-26T12:00:00Z",
};
const c = (over: Partial<ContainerInfo>): ContainerInfo => ({ ...base, ...over });

// A catalog that echoes the key and its parameters, so the tests read the choice of words.
const t = ((key: string, o?: Record<string, unknown>) => (o ? `${key} ${JSON.stringify(o)}` : key)) as unknown as TFunction;
const now = Date.parse("2026-11-29T12:00:00Z");

describe("reasons", () => {
  it("is empty for a running container with nothing wrong", () => {
    expect(reasons(base)).toEqual([]);
    expect(needsSomeone(base)).toBe(false);
  });
  it("says each thing that needs someone, in order", () => {
    expect(reasons(c({ incident: 4, health: "unhealthy" }))).toEqual(["incident", "unhealthy"]);
    expect(reasons(c({ state: "restarting" }))).toEqual([]); // the server does not count it either
    expect(reasons(c({ state: "exited", exit_code: 137, exit_requested: false, oom_killed: true }))).toEqual(["exited", "oom"]);
  });
  it("does not blame a container someone stopped, or one that finished cleanly", () => {
    expect(reasons(c({ state: "exited", exit_code: 143, exit_requested: true }))).toEqual([]);
    expect(reasons(c({ state: "exited", exit_code: 0, exit_requested: false }))).toEqual([]);
    expect(reasons(c({ state: "exited", exit_code: 1 }))).toEqual([]); // how it exited is not known
  });
  it("flags a gone container only when it was expected", () => {
    expect(reasons(c({ state: "gone" }))).toEqual([]);
    expect(reasons(c({ state: "gone", expected: true }))).toEqual(["vanished"]);
    expect(reasons(c({ state: "gone", health: "unhealthy" }))).toEqual(["unhealthy"]); // the server counts it
  });
});

describe("sorted and tally", () => {
  const list = [
    c({ name: "z-stopped", state: "exited", exit_code: 0, exit_requested: true }),
    c({ name: "b-ok" }),
    c({ name: "a-ok" }),
    c({ name: "m-bad", health: "unhealthy" }),
    c({ name: "gone", state: "gone" }),
  ];
  it("puts what needs someone first, then running by name, then the rest", () => {
    expect(sorted(list).map((x) => x.name)).toEqual(["m-bad", "a-ok", "b-ok", "gone", "z-stopped"]);
  });
  it("counts running and stopped apart, a gone container is neither", () => {
    expect(tally(list)).toEqual({ running: 3, stopped: 1, attention: 1 });
  });
  it("orders Coolify containers by their display name", () => {
    const ordered = sorted([
      c({ name: "z4k0s8cc4o4w", coolify: "wiki" }),
      c({ name: "traefik" }),
      c({ name: "x0wk4c0ocgg4", coolify: "blog" }),
    ]);
    expect(ordered.map((x) => x.name)).toEqual(["x0wk4c0ocgg4", "traefik", "z4k0s8cc4o4w"]);
  });
});

describe("labelOf and forgetTitle", () => {
  it.each([
    {
      desc: "Coolify single application shows resource name and raw uuid",
      item: c({ host: "docker1", name: "jc8wo4cwg4ks", coolify: "blog" }),
      want: { title: "blog", raw: "jc8wo4cwg4ks" },
    },
    {
      desc: "Coolify multi-component service uses server coolify_component",
      item: c({ host: "docker1", name: "web-svc123", coolify: "n8n", compose_service: "web", coolify_component: "web" }),
      want: { title: "n8n · web", raw: "web-svc123" },
    },
    {
      desc: "Coolify scaled replica keeps disambiguated coolify_component",
      item: c({ host: "docker1", name: "web-svc123-2", coolify: "n8n", compose_service: "web", coolify_component: "web (web-svc123-2)" }),
      want: { title: "n8n · web (web-svc123-2)", raw: "web-svc123-2" },
    },
    {
      desc: "Coolify multi-container without compose_service shows server raw fallback component",
      item: c({ host: "docker1", name: "aaa111", coolify: "stack", coolify_component: "aaa111" }),
      want: { title: "stack · aaa111", raw: "aaa111" },
    },
    {
      desc: "plain Docker container keeps its raw name without secondary text",
      item: c({ name: "traefik" }),
      want: { title: "traefik" },
    },
    {
      desc: "Coolify container whose raw name matches the Coolify name omits duplicate raw",
      item: c({ name: "blog", coolify: "blog" }),
      want: { title: "blog" },
    },
    {
      desc: "empty name on a plain container",
      item: c({ name: "" }),
      want: { title: "" },
    },
    {
      desc: "empty name on a Coolify application omits empty raw text",
      item: c({ name: "", coolify: "blog" }),
      want: { title: "blog" },
    },
    {
      desc: "empty name with coolify_component omits empty raw text",
      item: c({ name: "", coolify: "n8n", coolify_component: "web" }),
      want: { title: "n8n · web" },
    },
  ])("$desc", ({ item, want }) => {
    expect(labelOf(item)).toEqual(want);
  });

  it.each([
    {
      desc: "plain container uses its raw name",
      item: c({ name: "ghost" }),
      want: 'containers.forget_title {"name":"ghost"}',
    },
    {
      desc: "Coolify application includes both display title and raw container name",
      item: c({ name: "jc8wo4cwg4ks", coolify: "blog" }),
      want: 'containers.forget_title_named {"title":"blog","name":"jc8wo4cwg4ks"}',
    },
    {
      desc: "Coolify service component includes raw container name",
      item: c({ name: "web-svc123", coolify: "n8n", coolify_component: "web" }),
      want: 'containers.forget_title_named {"title":"n8n · web","name":"web-svc123"}',
    },
    {
      desc: "Coolify scaled replica does not repeat the raw name already in the title",
      item: c({ name: "web-svc123-2", coolify: "n8n", coolify_component: "web (web-svc123-2)" }),
      want: 'containers.forget_title {"name":"n8n · web (web-svc123-2)"}',
    },
  ])("forgetTitle: $desc", ({ item, want }) => {
    expect(forgetTitle(item, t)).toBe(want);
  });
});

describe("matches", () => {
  it("searches the name, Coolify resource, Compose service, image, host and Compose project, ignoring case and accents", () => {
    const x = c({ name: "Café-web", compose_project: "shop", compose_service: "frontend", coolify: "storefront" });
    expect(matches(x, "cafe")).toBe(true);
    expect(matches(x, "storefront")).toBe(true);
    expect(matches(x, "frontend")).toBe(true);
    expect(matches(x, "storefront cafe")).toBe(true);
    expect(matches(x, "NGINX")).toBe(true);
    expect(matches(x, "web1")).toBe(true);
    expect(matches(x, "shop web")).toBe(true);
    expect(matches(x, "redis")).toBe(false);
    expect(matches(x, "  ")).toBe(true);
  });
});

describe("span and stateText", () => {
  it("writes one unit", () => {
    expect([span(5), span(125), span(7200), span(3 * 86400 + 5000)]).toEqual(["5 s", "2 min", "2 h", "3 d"]);
  });
  it("words each state", () => {
    expect(stateText(base, now, t)).toBe('containers.state_running_for {"span":"3 d"}');
    expect(stateText(c({ state: "restarting" }), now, t)).toBe("containers.state_restarting");
    expect(stateText(c({ state: "exited", finished_at: "2026-11-29T10:00:00Z", exit_code: 137, exit_requested: false }), now, t)).toBe(
      'containers.state_exited_code {"span":"2 h","code":137}',
    );
    expect(stateText(c({ state: "exited", finished_at: "2026-11-29T10:00:00Z", exit_code: 137, exit_requested: true }), now, t)).toBe(
      'containers.state_stopped {"span":"2 h"}',
    );
    expect(stateText(c({ state: "exited", finished_at: "2026-11-29T11:59:00Z", exit_code: 0 }), now, t)).toBe('containers.state_exited {"span":"1 min"}');
    expect(stateText(c({ state: "gone", gone_at: "2026-11-28T12:00:00Z" }), now, t)).toBe('containers.state_gone {"span":"1 d"}');
    expect(stateText(c({ state: "mystery" }), now, t)).toBe("containers.state_unknown");
  });
});

describe("imageShort", () => {
  it("leaves repository and tag", () => {
    expect(imageShort("nginx:1.27")).toBe("nginx:1.27");
    expect(imageShort("ghcr.io/org/app:2.0")).toBe("org/app:2.0");
    expect(imageShort("registry.example.com:5000/app@sha256:" + "a".repeat(64))).toBe("app");
    expect(imageShort("myorg/app:1")).toBe("myorg/app:1");
    expect(imageShort("sha256:" + "ab".repeat(32))).toBe("abababababab");
  });
});

describe("facts", () => {
  it("is the image alone for a plain container", () => {
    expect(facts(base, undefined, t)).toEqual(["nginx:1.27"]);
  });
  it("adds only what there is to say, omitting unhealthy and noting unexpected exit code", () => {
    const out = facts(c({ compose_project: "shop", health: "healthy", expected: true }), 3, t);
    expect(out).toEqual([
      "nginx:1.27",
      'containers.fact_compose {"project":"shop"}',
      "containers.health_healthy",
      'containers.fact_restarts {"count":3}',
      "containers.fact_expected",
    ]);
    expect(facts(c({ health: "unhealthy" }), undefined, t)).toEqual(["nginx:1.27"]);
    expect(facts(c({ state: "exited", exit_requested: false, exit_code: 137 }), undefined, t)).toEqual([
      "nginx:1.27",
      'containers.fact_exit_code {"code":137}',
    ]);
  });
});

describe("containerRule, stateAt and rowStateWord", () => {
  it("uses the incident's own severity, medium for non-incident attention, and none when calm", () => {
    expect(containerRule(base)).toBeUndefined();
    expect(containerRule(c({ health: "unhealthy" }))).toBe("medium");
    expect(containerRule(c({ incident: 11, state: "gone", expected: true }), "high")).toBe("high");
    expect(containerRule(c({ incident: 11 }), "critical")).toBe("critical");
    expect(containerRule(c({ incident: 11 }), "info")).toBeUndefined();
    expect(containerRule(c({ incident: 11, health: "unhealthy" }), "info")).toBe("medium");
  });

  it("picks the state timestamp and omits state words already shown as a mark", () => {
    const vanished = c({ state: "gone", expected: true, gone_at: "2026-11-28T12:00:00Z" });
    expect(stateAt(vanished)).toBe("2026-11-28T12:00:00Z");
    expect(rowStateWord(vanished, reasons(vanished), t)).toBeNull();

    const exited = c({ state: "exited", exit_requested: false, exit_code: 137, finished_at: "2026-11-29T10:00:00Z" });
    expect(stateAt(exited)).toBe("2026-11-29T10:00:00Z");
    expect(rowStateWord(exited, reasons(exited), t)).toBeNull();

    const stopped = c({ state: "exited", exit_requested: true, exit_code: 0, finished_at: "2026-11-29T10:00:00Z" });
    expect(rowStateWord(stopped, reasons(stopped), t)).toBe("containers.state_stopped_short");
    expect(rowStateWord(base, reasons(base), t)).toBe("containers.state_running");
  });
});

describe("actionsOf", () => {
  it("gives the switch to operators, forget only for a gone container, the incident to all", () => {
    expect(actionsOf(base, false)).toEqual({ toggle: null, forget: false, incident: null });
    expect(actionsOf(base, true)).toEqual({ toggle: "expect", forget: false, incident: null });
    expect(actionsOf(c({ expected: true, state: "gone", incident: 9 }), true)).toEqual({ toggle: "unexpect", forget: true, incident: 9 });
    expect(actionsOf(c({ state: "gone" }), false).forget).toBe(false);
  });
});

describe("headerOf and shown", () => {
  const h = { engine: { state: "ok" as const, kind: "docker" as const, version: "27.1", cgroup_v2: true, omitted: 2 }, containers: [base, c({ name: "x", state: "exited" })] };
  it("says the engine, the counts and what was left out", () => {
    expect(headerOf(h)).toEqual({ engine: "Docker 27.1", running: 1, stopped: 1, omitted: 2, note: "" });
  });
  it("explains an engine that cannot be read, and missing usage", () => {
    expect(headerOf({ ...h, engine: { ...h.engine, state: "unreachable" } }).note).toBe("unreachable");
    expect(headerOf({ ...h, engine: { ...h.engine, state: "unknown" } }).note).toBe("unknown");
    expect(headerOf({ ...h, engine: { ...h.engine, cgroup_v2: false } }).note).toBe("cgroup_v1");
    expect(headerOf({ ...h, engine: { ...h.engine, kind: "podman", version: "4.9" } }).engine).toBe("Podman 4.9");
  });
  it("has no section for a host that never reported an engine", () => {
    expect(shown(undefined)).toBe(false);
    expect(shown({ engine: { state: "none", cgroup_v2: false, omitted: 0 }, containers: [] })).toBe(false);
    expect(shown(h)).toBe(true);
    expect(shown({ engine: { state: "unknown", cgroup_v2: false, omitted: 0 }, containers: [base] })).toBe(true);
  });
});

describe("visible", () => {
  const many = Array.from({ length: COLLAPSE + 5 }, (_, i) => c({ name: `c${String(i).padStart(2, "0")}`, health: i === 3 ? "unhealthy" : undefined }));
  it("lists every row up to the collapse", () => {
    expect(visible(many.slice(0, COLLAPSE), "", false).rows).toHaveLength(COLLAPSE);
  });
  it("above it folds all but what needs someone, until all are asked for", () => {
    const v = visible(many, "", false);
    expect(v.rows.map((x) => x.name)).toEqual(["c03"]);
    expect(v.folded).toBe(COLLAPSE + 4);
    expect(visible(many, "", true).rows).toHaveLength(COLLAPSE + 5);
  });
  it("a search lists what it finds", () => {
    expect(visible(many, "c1", false).rows.length).toBe(10);
  });
});

describe("groupByHost", () => {
  it("puts the hosts with a problem first, then by name", () => {
    const g = groupByHost([c({ host: "b" }), c({ host: "a" }), c({ host: "z", health: "unhealthy" })]);
    expect(g.map((x) => [x.host, x.attention])).toEqual([["z", 1], ["a", 0], ["b", 0]]);
  });
});

describe("usage", () => {
  it("asks once for every container, limited to a host when given", () => {
    expect(usageQueries().cpu).toBe("sum by (host, container) (rate(epiak_container_cpu_seconds_total[5m]))");
    expect(usageQueries('we"b').memory).toBe('epiak_container_memory_working_set_bytes{host="we\\"b"}');
  });
  it("lays the answers out by host and container", () => {
    const m = usageByContainer({
      cpu: [{ metric: { host: "web1", container: "web" }, value: 0.25 }],
      memory: [{ metric: { host: "web1", container: "web" }, value: 1000 }],
      limit: [{ metric: { host: "web1", container: "web" }, value: 4000 }],
      exits: [{ metric: { host: "web1", container: "db" }, value: 2 }],
    });
    expect(m.get("web1/web")).toEqual({ cpu: 0.25, memory: 1000, limit: 4000 });
    expect(m.get("web1/db")).toEqual({ exits24h: 2 });
  });
});

describe("containerLines", () => {
  const since = new Date("2026-11-28T12:00:00Z");
  const ev = (container: string, at: string, kind: ContainerEvent["kind"] = "container_exited", host = "web1"): ContainerEvent => ({ host, at, kind, container, detail: {} });
  it("makes one line for a host, kind and hour, newest first", () => {
    const lines = containerLines(
      [ev("a", "2026-11-29T10:05:00Z"), ev("b", "2026-11-29T10:40:00Z"), ev("a", "2026-11-29T10:20:00Z"), ev("a", "2026-11-29T08:00:00Z"), ev("c", "2026-11-29T10:10:00Z", "container_image_changed")],
      since,
    );
    expect(lines.map((l) => [l.kind, l.count, l.containers])).toEqual([
      ["container_exited", 3, ["b", "a"]],
      ["container_image_changed", 1, ["c"]],
      ["container_exited", 1, ["a"]],
    ]);
  });
  it("calls each container what a person calls it, its Coolify resource (spec 099)", () => {
    const lines = containerLines([{ ...ev("jc8wo4cwg4ks", "2026-11-29T10:05:00Z", "container_image_changed"), title: "blog" }, ev("traefik", "2026-11-29T10:06:00Z", "container_image_changed")], since);
    expect(lines.map((l) => [l.containers, l.titles])).toEqual([[["traefik", "jc8wo4cwg4ks"], ["traefik", "blog"]]]);
  });
  it("leaves out what is older than the window, and caps the lines", () => {
    expect(containerLines([ev("a", "2026-11-01T00:00:00Z")], since)).toEqual([]);
    const flood = Array.from({ length: 40 }, (_, i) => ev("a", "2026-11-29T10:00:00Z", "container_exited", `h${i}`));
    expect(containerLines(flood, since)).toHaveLength(12);
  });
});

describe("sharedReasons", () => {
  it("lifts reasons shared by every container in a group of two or more, never an incident", () => {
    const a: ContainerInfo = { ...base, name: "a", state: "gone", expected: true, incident: 10 };
    const b: ContainerInfo = { ...base, name: "b", health: "unhealthy", incident: 11 };
    const c: ContainerInfo = { ...base, name: "c", health: "unhealthy" };
    expect(sharedReasons([a, b])).toEqual([]); // each row keeps the link to its own incident
    expect(sharedReasons([a])).toEqual([]);
    expect(sharedReasons([b, c])).toEqual(["unhealthy"]);
    expect(sharedReasons([a, c])).toEqual([]);
  });
});
