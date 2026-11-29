# Writing an Epiak plugin (instructions for AI assistants and people)

You are writing a **discovery plugin** for Epiak, a monitoring system. A plugin is one WebAssembly
module, built from Go, that Epiak runs in a sandbox. It reads a source (an API) and answers with the
**objects** it finds: servers, machines, applications. Epiak turns them into hosts, dependencies and
alerts. **A plugin only reads.** It never starts, stops or changes anything it sees.

The full contract and a complete example are in `docs/plugins/guide.md` of the Epiak repository
(one page, self-contained). The JSON Schema is `docs/plugins/epiak.plugin.v1.schema.json`.

## What you write

Edit `main.go`. Three functions, registered in `init()`:

| Function | Required | What it does |
|---|---|---|
| `describe() pluginkit.Description` | yes | name, version, title, the **settings** it needs, the **hosts** it reaches |
| `test(Settings) error` | no (delete it and Epiak runs `discover` instead) | checks the settings work |
| `discover(Settings) ([]Object, error)` | yes | reads the source, returns the objects |

`main()` stays empty. Do not write exports, memory management or JSON for the ABI: the kit does it.

## Rules that are not negotiable

1. **No network except through the kit**: `pluginkit.Get`, `GetJSON` or `Do`. Do not import `net/http`
   to send requests: WebAssembly has no sockets. (`net/http` types are fine for parsing.)
2. **Declare every host you reach.** The URL settings whose host you call go in `Hosts` of
   `describe`. Calling any other host fails with `host_not_approved`.
3. **No files, no environment, no arguments, no goroutines that outlive the call.** The module is
   started fresh for every call and has nothing of the machine.
4. **Limits**: 64 MiB of memory, 30 s per call, 4 MiB per HTTP answer, 64 KiB of output. Page through
   big answers; stream-decode if you must. Over a limit, Epiak stops the call.
5. **Object ids are stable**: the same thing has the same `id` on every run, derived from the source
   (its uuid, vmid, name), never from a counter or the time.
6. **Kinds**: `node` (a machine that has an address), `guest`, `container`, `application`, `service`,
   `device` (a client a network controller sees). **States**: `up`, `down`, `stopped`, `unknown`.
   `stopped` is a thing that is off on purpose; `down` is a thing that should be up and is not.
7. **`parent`** is the `id` of the object this one runs on (a guest's node, an application's server).
   It must be in the same answer.
8. **Secrets** go in settings of type `secret`. Never log them, never put them in object labels.
9. Report failures a person can fix with `pluginkit.Errorf("unauthorized", "the token was refused")`:
   a short lower-case code and a sentence. Do not panic on bad input.
10. Use only the standard library and the kit. **No TinyGo**: build with the standard Go toolchain.

## The loop

```bash
go test ./...        # runs your functions natively, then builds the module and runs it
                     # the way Epiak does (TestContract), saying what is wrong and where
```

`TestContract` fails with lines like `discover.objects[2].kind: "vm" must be one of node, guest, ...`.
Fix exactly what it names and run it again until it passes. Write a test with a fake HTTP server
(`httptest.NewServer`) that answers like the real source, including errors (401, 500, empty lists).

Build the module: `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o my-plugin.wasm .`
Upload it in Epiak under **Settings › Plugins**, or copy it to the `plugins/` folder of Epiak's data
directory. It is installed switched off: the administrator sees what it asks for, approves the hosts,
and turns it on. A plugin that is not signed by the Epiak project shows a notice that it is someone
else's code: that is normal for your own plugin.

## Checklist before you say it is done

- [ ] `go test ./...` passes, `go vet ./...` is clean.
- [ ] Every URL setting you call is listed in `Hosts`.
- [ ] Every object has `id`, `kind`, `name`, `state`; guests and applications have a `parent`.
- [ ] Errors have codes; a wrong token gives `unauthorized`, an unreachable source gives a clear message.
- [ ] No secret in logs or labels.
- [ ] `Name` and `Version` in `describe` are right (they show in Settings › Plugins).
