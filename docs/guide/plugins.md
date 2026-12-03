# Plugins

A plugin teaches Epiak to discover objects it does not see by itself: the servers, machines and
applications behind an API become hosts, with their dependencies, state and incidents, as the nodes
and guests of a [Proxmox VE](packages.md) cluster or the resources of a [Coolify](coolify.md)
instance do. A plugin is one WebAssembly module that runs inside the server, in a sandbox: it has
no files, no environment and no network of its own, a ceiling on memory and on time, and reaches
only the hosts you approve. It only reads; it never starts, stops or changes anything it sees.

Writing one, in Go, is covered in [Writing Epiak plugins](../plugins/guide.md). Epiak's own readers of
Proxmox VE and Coolify are still built in; they move behind this contract later.

A plugin can also provide an **agent** to talk to, as [Epibot](epibot.md) does. The project's own
plugins are published with every release, one module each (`epiak-plugin-<name>.wasm`), signed
with the other release files.

## Installing

Only an administrator installs, configures and activates a plugin. **Plugins** is a group of its own
in the Settings index, and its screen lists every installed plugin as a row: its name, a mark (*On*,
*Off* or *Failing*), its version, who made it, how many objects it reads and when it last read. The
row's one button is **Turn on** (for a plugin that is off and ready) or **Open**; behind the toggle
at its right are **Turn off**, which keeps everything and only stops reading, and **Remove**, which
first says what goes with it (its settings, the hosts it created and, for those, their history stays;
the hosts it adopted stay, no longer read by it). Installing is in **Settings › Plugins**:

- **Upload a plugin**: choose the `.wasm` module and, if it came with one, its `.sig` signature file.
  It is installed under the name it describes, or under another you give (install the same module
  twice under two names to read two sources).
- Or copy the module to the **`plugins/` folder of the data directory** and press **Rescan the
  folder** (Epiak also reads the folder at start). A file that is not a plugin is listed with the
  reason.

A module is **refused, with the reason**, when it has no `epiak_abi` (it was not built for Epiak),
when it was built with an Extism kit, when it asks for something Epiak does not provide, or when
its description is not valid. A plugin is installed **switched off**; nothing of it has run except
its description.

## What it asks for

Open the plugin. Before anything runs you see its name and version, the **credentials** it needs,
and, once its address is filled in, the **hosts it will reach**. Fill in its settings (a secret is
stored sealed and never shown again, like every other secret), **save**, then **approve** each host
it will reach and save again. The plugin can call those hosts and no others; a redirect to a host
you did not approve is refused. A changed address needs a new approval.

**Test** runs the plugin's own test, or, when it has none, its discovery, and shows the objects it
found or the error. Nothing is changed. Then switch the plugin **Active**: needs the notice below
acknowledged (when unofficial), the required settings and every host approved.

## Official and unofficial

A plugin is **official** when its signature (`name.wasm.sig`, next to the module) verifies against
the project's key, which is embedded in Epiak. Anything unsigned, or signed by another key, is
**unofficial**: Epiak says, before it is activated and on its page, that it is someone else's code
that the project did not review, and you confirm it before the plugin runs, even to test it. No
setting hides the notice. (The project's key is not embedded in this version, so every plugin is
unofficial.)

## Limits

Under **Limits**, per plugin: the memory ceiling (default 64 MiB, up to 256), the time per call
(30 s, up to 300), the discovery interval (60 s, 30 to 3600) and the largest HTTP answer (4 MiB, up
to 16). A plugin over its memory or time is stopped and the call counts as a failure; Epiak goes on.
Its output is kept to 64 KiB per call in the log.

## What it becomes

A **node** or **device** becomes a host (it adopts the host that has both its name and its address,
if one exists; a host that has only one of them is [suggested](#one-machine-several-sources), not
adopted) and, when it has an address and is up, a ping decides its state. Any other object becomes a
host that depends on the object it runs on. A host takes its state from the plugin when no ping
decides it: *down* opens an incident, with what depends on it impacted; *stopped* and *unknown*
raise nothing. A host the plugin created goes when its object leaves; an adopted one only loses the
link. Removing the plugin removes its hosts the same way, and deletes its module.

## One machine, several sources

The same machine can be known from several places: an agent runs on it, a plugin reads the
hypervisor it runs on, somebody added it by hand. Each source makes its own host, so the machine
would show up twice. Epiak compares what each source says the machine is:

- the agent reports its `machine-id`, hostname and MAC addresses (an agent from before this keeps
  working, it just reports none);
- a plugin's object carries its name, addresses and `identifiers` (`mac`, `machine-id`, `hostname`,
  and its own such as `proxmox.vmid`);
- a host added by hand has its name and address.

**Equal name and equal address** join by themselves, and the audit log says so. Anything else is only
a **suggestion**, never joined until an administrator confirms: an equal `machine-id`, MAC address or
`proxmox.vmid` (inside one cluster), or an equal name, or an equal address. A MAC address (or
`machine-id`) that two objects of one source carry, such as a cloned VM, is never evidence on its own.

Suggestions are in **Suggested matches** at the top of the **Hosts** screen, and on the page of each
host they concern. **Join** makes the host keep its name, address, checks, agent and history and also
read the plugin's object; the host the plugin made for it goes away. **Not the same** dismisses the
suggestion for good. A joined host shows the link on its page, with **Split**, which gives the object
a host of its own again (and is not suggested again). Joining, dismissing and splitting are audited.

Only a host that a plugin made for an object can join another host, and only into a host no plugin
reads yet: two plugins reading one machine are not suggested. The built-in Proxmox VE and Coolify
readers keep adopting a host by name *or* address, as before.

## When a plugin fails

A plugin that fails (it reports an error, a host is not approved, it goes over its limits) or is too
slow opens an incident **of its own**, named after the plugin, as an unreachable Proxmox VE cluster
does; the hosts it decides are held under it, not one incident each. It closes when a discovery
succeeds.

## Everything is audited

Installing (upload or folder), acknowledging the notice, approving hosts, changing settings and
limits, activating, deactivating, testing and removing are in the audit log, with who did it. The
configuration (settings, approved hosts, limits, whether it runs) travels in the
[configuration file](configuration-files.md) with secrets as placeholders; the module itself stays
in the data directory, and a file can configure a plugin that is installed but never install one.
