# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
"""Knowledge entries for the benchmark (spec 009, research R11), as the import files of Epiak.

usage: seed_knowledge.py <hosts> <entries> <out-prefix>

Writes <out-prefix>-1.tar, -2.tar, ... of at most 5 000 entries each, so every file stays under the
import's 64 MB. Every type, 1 to 10 KB of text, subjects over the benchmark's hosts. Only the
standard library.
"""
import io
import random
import sys
import tarfile

hosts, total, prefix = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
random.seed(9)
words = ("disk full nginx worker restart certificate rotation backup snapshot replication lag timeout dns resolver "
         "kernel update memory leak swap pressure firewall rule vlan switch port cable power supply ups battery "
         "database vacuum index lock contention queue consumer retry upstream proxy cache eviction cron job log "
         "rotation inode quota mount nfs share latency packet loss route gateway failover primary replica").split()


def text(n):
    out, size = [], 0
    while size < n:
        line = " ".join(random.choice(words) for _ in range(random.randint(6, 16))).capitalize() + "."
        out.append(line)
        size += len(line) + 1
    return "\n".join(out)


def entry(i):
    typ = random.choice(["resolution", "resolution", "runbook", "known_issue", "postmortem", "note"])
    host = f"host-{random.randrange(hosts):03d}"
    subjects = [f"host:{host}"] if random.random() < 0.9 else ["epiak:any"]
    fields = {"resolution": {"symptom": text(80), "cause": text(120), "fix": text(80)},
              "runbook": {"when": text(60), "steps": text(600)},
              "known_issue": {"symptom": text(80), "workaround": text(120)},
              "postmortem": {"summary": text(300), "impact": text(120), "follow_ups": text(200)},
              "note": {}}[typ]
    head = [f"type: {typ}", f"title: {' '.join(random.choice(words) for _ in range(5))} on {host}", "status: confirmed",
            "subjects: [" + ", ".join(subjects) + "]"]
    for k, v in fields.items():
        head.append(f"{k}: |-\n" + "\n".join("  " + line for line in v.split("\n")))
    body = text(random.randint(1000, 10000))
    return f"knowledge/{typ}/bench-{i}.md", "---\n" + "\n".join(head) + "\n---\n\n" + body + "\n"


part, i = 0, 0
while i < total:
    part += 1
    with tarfile.open(f"{prefix}-{part}.tar", "w") as tar:
        for _ in range(min(5000, total - i)):
            name, content = entry(i)
            data = content.encode()
            info = tarfile.TarInfo(name)
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
            i += 1
    print(f"{prefix}-{part}.tar")
