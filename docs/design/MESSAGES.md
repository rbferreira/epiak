# How Epiak words its messages

Every sentence Epiak shows about an incident, on a screen or in a notification, follows the rules
below, in English and in Brazilian Portuguese alike. They come from the maintainer's reading of
the first rewrite (spec 099): "a frase é melhor de entender do que essa separação seca", and
"'Host normalizado' não é solução! Normalizado por quê?". Read this before adding or changing a
message; the catalogs are `locales/*.json` (server, notifications) and `web/app/src/locales/*.json`
(screens).

## The rules

1. **A situation is a sentence.** Whatever tells what is happening names its subject by kind,
   with an article, as a person would say it: "O host web1 está com pouca memória" / "The host
   web1 is low on memory"; "A checagem http de git1 está falhando" / "The http check of git1 is
   failing". Never "web1 · pouca memória" nor "pouca memória em web1" for a situation.
2. **"·" joins short loose facts, nothing else.** "crítico · aberto há 12 min", "agora 4,2% ·
   limite 5%", "info · registro informativo". A ":" or a "," never does the job of "·", and "·"
   never glues a subject to its predicate.
3. **Who did what is a sentence with that person as the subject**: "alex marcou o host web1 como
   Sob demanda" / "alex set the host web1 to On demand"; "alex está atuando neste incidente".
4. **A closing says what happened, then that the incident closed.** Two sentences, always in this
   order: what ended or what was done (with who, when Epiak knows it), then "O incidente foi
   encerrado." / "The incident was closed." Examples:
   "alex desativou o host web1. O incidente foi encerrado." /
   "O contêiner blog em docker1 não existe mais. O incidente foi encerrado."
5. **A recovery says what came back**, with the value when there is one, never a bare "voltou ao
   normal": "O host web1 voltou a responder" / "The host web1 answers again"; "A memória livre de
   web1 voltou a 12% (limite 5%)" / "Free memory on web1 is back to 12% (limit 5%)". When the
   incident waited to be sure: "Ficou 5 min estável e o incidente foi encerrado." / "It stayed
   stable for 5 min and the incident was closed."
6. **Something that only happened is information.** A new image, a new port, a firewall change,
   a restart without a clean shutdown, a kill for lack of memory: its record ends with one
   sentence, the same everywhere: "Apenas um registro informativo: não há nada a resolver." /
   "Only an informative record: there is nothing to resolve." Its card says "info · registro
   informativo".
7. **Silence is not a recovery.** When the data behind an open incident stops because its source
   went quiet (the host stopped answering, the agent stopped sending), the incident stays open
   and says so: "Os dados pararam de chegar às 22:10 porque o host web1 parou de responder; o
   incidente continua aberto." When the measured thing itself is gone and its source still
   reports, the incident closes and says that: "O disco /var não aparece mais nos dados de web1.
   O incidente foi encerrado."

## Brazilian Portuguese

pt-BR is composed in Portuguese, the way a Brazilian sysadmin would write it, never translated from
the English sentence. The maintainer, 2026-12-09: "Vc ta falando um portugues muito estranho na
hora de escrever as mensagens do epiak, parece q ta fazendo traduçao literal do ingles ou ta usando
portugues de portugal". His pattern, by example: "O Epiak parou de receber os dados do serviço
backup-sync no host nas1…" and "O Epiak não monitora mais o serviço … no host nas1." (his
example, with the names swapped for examples).

8. **Name the thing by its kind and its name, every time.** "o serviço X no host Y", "o disco /var
   do host Y", "a memória do host Y", "a checagem http de git1". Never "este limite", "deste
   limite", "a fonte", "o objeto", nor an incident's title in quotes standing for the thing.
9. **Epiak, or the thing, is the subject, in the active voice.** "O Epiak parou de receber os dados
   do serviço X…", "O Epiak não monitora mais o serviço X…", not "Os dados pararam de chegar…" when
   it is Epiak that stopped seeing them.
10. **The words a Brazilian uses.** "o problema foi resolvido" (not "acabou"), "monitorar" (not
    "acompanhar" a limit), "não é possível saber" (not "não tem como saber"), "repetidamente"
    (never "em laço"). Avoid calques of English: "X não acontece mais", "deixou de ser
    ultrapassado", a relative clause hung on a name ("do host web1, que continua respondendo"),
    "estar sendo feito", "realizar"/"efetuar" for "fazer", "através de" for "por"/"pelo", "seu"/
    "sua" where the article does, chains of gerunds. And never European Portuguese: "ecrã",
    "ficheiro", "utilizador", "registo", "contacto", "facto", "está a fazer".

## The forms of each message

| Message | Form | pt-BR | en |
|---|---|---|---|
| Title | situation sentence, no final period | O host web1 está com pouca memória | The host web1 is low on memory |
| Reason line | short facts with "·", or one short clause | agora 4,2% · limite 5% | now 4.2% · limit 5% |
| Timeline, opening | title, then the reason after "·" | O host web1 está com pouca memória · agora 4,2% · limite 5% | The host web1 is low on memory · now 4.2% · limit 5% |
| Timeline, closing | the closing's first sentence | A memória livre de web1 voltou a 12% (limite 5%) | Free memory on web1 is back to 12% (limit 5%) |
| Card's small line | facts | crítico · durou 12 min | critical · lasted 12 min |
| Incident page, closing | both sentences of rule 4 | …voltou a 12% (limite 5%). Ficou 5 min estável e o incidente foi encerrado. | …is back to 12% (limit 5%). It stayed stable for 5 min and the incident was closed. |
| Notification, first line | marker, title | 🟠 O host web1 está com pouca memória | 🟠 The host web1 is low on memory |
| Notification, reminder | marker, title, "·" how long | 🟠 O host web1 está com pouca memória · há 2 h | 🟠 The host web1 is low on memory · for 2 h |
| Notification, closed | ✅ the closing's first sentence; then how long | ✅ O host web1 voltou a responder ⏎ O incidente foi encerrado após 12 min. | ✅ The host web1 answers again ⏎ The incident was closed after 12 min. |

| A limit's name (Limits screen) | the condition it watches, a noun phrase | Serviço do sistema com falha | Failed system service |
| A host row's badge (short form) | what is wrong without the host, by kind when it is not the host itself, then "·" and the value | pouca memória · 4,2% / contêiner blog reiniciando repetidamente | low memory · 4.2% / container blog keeps restarting |
| Several closings of the same object at once | the sentence, then "·" and how many | O host pve1 voltou a responder · 8 incidentes | The host pve1 answers again · 8 incidents |

A first line that would pass 64 characters is cut after the title by the notifier, never in the
middle of the marker or the subject.

## Where short forms are allowed

A sentence is the rule. A short form, with no subject and no final period, is allowed only in
these places, always written the same way:

- **Badges and chips** on a row (the hosts list): what is wrong, then "·" and the value.
- **State words and labels**: a state chip ("encerrado", "resolvido", "em manutenção"), a column
  or fact label ("Encerrado em", "Quem está atuando"), a severity.
- **The small line of a card or a row**: loose facts joined by "·" ("crítico · durou 12 min").
- **A limit's name** on the Limits screen: the condition it watches, a noun phrase.

A duration is written the same way in sentences and short forms alike: its two largest units,
each with a space before its symbol: "45 s", "5 min", "2 h", "1 h 19 min", "2 d 3 h". The glued
"78d 0h" belongs only to a metric's readout on a chart (an uptime, an age), never to a sentence,
a card or a list. A count is a whole number with its noun and its plural: "1 vez", "3 vezes",
"há 9 dias", "1 lembrete", never "3,00".

## Glossary: one idea, one word

| Idea | pt-BR | en |
|---|---|---|
| a machine Epiak watches | host | host |
| a test Epiak runs | checagem | check |
| a Docker container | contêiner | container |
| a system service (systemd, OpenRC, Windows) | serviço | service |
| a value Epiak compares | limite | limit |
| what opens when something fails | incidente | incident |
| something that only happened | registro informativo | informative record |
| a machine normally off | Sob demanda | On demand |
| a planned quiet period | manutenção | maintenance |
| ended because it came back | resolvido | resolved |
| ended for any other reason | encerrado | closed |
| others reached by the same failure | afetados | affected |
| the program on a host that reports | agente | agent |
| a Proxmox VE guest | convidado | guest |
| a member of a Proxmox VE cluster, as Proxmox sees it (offline in the cluster, its storage) | nó | node |
| a Prometheus endpoint Epiak scrapes | fonte de métricas | metrics source |
| a Proxmox storage | armazenamento | storage |
| a device a UniFi controller manages | dispositivo | device |
| where a container runs | "o contêiner blog no host docker1" | "the container blog on the host docker1" |

Every situation and every closing has its subject, also on the incident page's lines ("O host
sensor1 oscilou 16 vezes…", "O host sensor1 parou de oscilar…"), and a notice line is a sentence
("Aviso de abertura enviado por Telegram ops").

Never in what a person reads: root, object, series, threshold key, unit (systemd), resolution
codes (`on_demand`, `no_data`), a uuid.

## What stays as it is

Machine-facing parts never change shape: coded reasons (`@code|param`), resolution codes, API and
webhook field names, metric names, the variables of notification templates (new ones may be added).
