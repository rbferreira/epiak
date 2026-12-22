# Templates: changes of spec 101

Adds to `specs/002-checks-incidents/contracts/templates.md`. Wording follows `docs/design/MESSAGES.md`.

## Events

| Event | When | Message |
|---|---|---|
| `settling` | 5 min after a start that settles, when something is still held | new message, every channel, no incident |
| `settled` | the end of the settling: 10 min after the start, or 5 min when nothing was held | new message, every channel, no incident |

`started` and `restarted` are unchanged events; a start that settles fills `{settle_wait}`. None of
these messages is held by quiet hours or routed by rules: like the start, they reach every enabled
channel.

## Variables

| Variable | Example (pt-BR) | Events |
|---|---|---|
| `{settle_wait}` | O Epiak espera até 10 min para tudo subir antes de abrir alertas. | started, restarted (empty when the start does not settle) |
| `{stopped_at}` | 15:59 (configured time zone) | settling, settled |
| `{unclean_hosts}` | pve1, pve2, web1 | settling, settled |
| `{unclean_count}` | 3 | settling, settled |
| `{still_out}` | one line per thing still out: "• O host nas2 está fora do ar.", at most 10, then "• e mais 3" | settling |
| `{still_out_count}` | 4 | settling |
| `{settling_head}` | 5 min depois da volta do Epiak, 4 coisas ainda estão fora: | settling |
| `{settle_rest}` | 5 min (what is left of the wait: the end of the settling minus its partial) | settling |
| `{not_back}` | one line per incident that opened, with its link when Epiak's public address is set | settled |
| `{not_back_count}` | 1 | settled |
| `{left_off}` | lab1, notes | settled |
| `{settled_head}` | Depois da parada das 15:59: 6 hosts reiniciaram sem desligar direito (…), o que indica queda de energia. 1 coisa não voltou: | settled |
| `{settled_tail}` | Todo o resto voltou. Ficaram desligados por não iniciarem no boot: lab1, notes. | settled |

A variable whose value ends with ":" keeps it, although a line's trailing separators are otherwise
removed when a variable is empty.

## Defaults

| Event | en | pt-BR |
|---|---|---|
| `started` | 🟢 Epiak {epiak_version} started⏎{downtime}⏎{settle_wait} | 🟢 Epiak {epiak_version} iniciado⏎{downtime}⏎{settle_wait} |
| `restarted` | 🟠 Epiak {epiak_version} restarted unexpectedly⏎{downtime}⏎{settle_wait} | 🟠 Epiak {epiak_version} reiniciou inesperadamente⏎{downtime}⏎{settle_wait} |
| `settling` | {settling_head}⏎{still_out}⏎Epiak waits another {settle_rest} before opening alerts. | {settling_head}⏎{still_out}⏎O Epiak espera mais {settle_rest} antes de abrir alertas. |
| `settled` | {settled_head}⏎{not_back}⏎{settled_tail} | {settled_head}⏎{not_back}⏎{settled_tail} |
