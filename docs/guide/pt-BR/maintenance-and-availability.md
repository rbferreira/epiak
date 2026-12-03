# Manutenção e disponibilidade

## Manutenção

Coloque um host ou uma checagem em manutenção antes de trabalhos planejados. Tudo que depende deles também entra em manutenção.

- **Uma chave**, ligada até você desligá-la:
  `{"object": "host:pve1", "kind": "switch", "active": true}`, depois `PATCH` com `"active": false`.
- **Uma janela**, com início e fim definidos:
  `{"object": "host:pve1", "kind": "once", "starts_at": "2026-10-17T22:00:00Z", "ends_at": "2026-10-18T02:00:00Z"}`.
- **Uma janela semanal**, em dias escolhidos, a partir de um horário, por uma duração, no fuso horário do Epiak (a configuração `timezone`; o fuso da máquina por padrão):
  `{"object": "host:pve1", "kind": "weekly", "weekdays": ["sun"], "local_start": "02:00", "duration_s": 7200}`.
  Ela mantém o horário local mesmo durante mudanças de horário de verão.
- **Uma janela mensal**, num dia do mês (`"month_day": 1`; 31 significa o último dia nos meses mais
  curtos) ou no N-ésimo dia da semana (`"month_week": 2, "month_weekday": "tue"` para a segunda
  terça; `5` significa a última), a partir de `local_start`, por `duration_s`.
- **Uma janela cron**, a opção avançada: `{"kind": "cron", "cron": "0 2 * * 0", "duration_s": 3600}`
  começa a cada combinação dos cinco campos (minuto, hora, dia do mês, mês, dia da semana), no fuso
  horário do Epiak.

Toda janela recorrente dura no máximo 7 dias.

Operadores e administradores gerenciam a manutenção (`/api/v1/maintenance`); toda alteração fica registrada no log de auditoria.

### Pelas telas

- **Colocar em manutenção** é o primeiro botão do cabeçalho de um host e da página de uma checagem, para operadores. Escolha 1 h, 4 h, amanhã às 08:00, sem prazo, ou uma data e hora; acrescente uma nota se quiser. Cria uma janela única (ou uma chave, sem prazo) a partir de agora.
- Enquanto uma chave ou uma janela única está em andamento, o cabeçalho diz "Em manutenção até …" e oferece **Encerrar manutenção**, que encerra a janela agora. A janela continua na tela Manutenção, encerrada, e o tempo que ela cobriu continua contado como manutenção nos relatórios de disponibilidade. As checagens na lista de um host mostram o mesmo na própria linha.
- Na barra de seleção da lista de Hosts, **Encerrar manutenção** é o par de "Manutenção…": encerra as chaves e janelas únicas em andamento no que está selecionado e diz o que não conseguiu encerrar.
- Uma janela recorrente é editada ou removida na tela **Manutenção**; **Encerrar agora** lá encerra uma chave ou uma janela única.
- Um host em manutenção porque está **Sob demanda** e a máquina está parada não tem janela para encerrar: ele acompanha a máquina. O cabeçalho diz isso; desligue o Sob demanda para vigiá-lo mesmo parado.

Durante a manutenção:

- nenhum incidente abre para um objeto em manutenção, nem para o que depende dele, nem para um guest Sob demanda parado: não vira incidente e ninguém é avisado. A série de estado continua registrando o tempo como manutenção, então os relatórios de disponibilidade não mudam;
- quando a manutenção termina (a janela acabou, você a encerrou ou o guest parado ligou) e o objeto ainda falha, um incidente comum abre nesse momento e é notificado como qualquer outro;
- um incidente que já estava aberto quando a manutenção começou não é tocado: o problema é anterior a ela. Ele mantém sua conversa: sua resolução é notificada e ele não recebe lembretes enquanto a janela durar.

Um host **Sob demanda** desligado fica em silêncio em tudo o que é dele: o ping, o agente, as checagens, os limites, os contêineres, as portas e o firewall. Marcar um host Sob demanda enquanto ele está desligado encerra o que está aberto nele, e o mesmo vale quando a máquina desliga depois: o encerramento de cada incidente diz "encerrado, o host foi marcado Sob demanda", e a página do incidente diz quem marcou. Quando a máquina liga de novo, tudo volta a ser vigiado; um agente que continua sem enviar dados um minuto depois de a máquina responder abre um incidente.

Alguns incidentes falam de algo que **aconteceu**, e não de um estado: um contêiner atualizado para uma imagem nova, um programa encerrado por falta de memória, um reinício sem desligar direito, um firewall alterado ou enfraquecido, uma porta nova acessível por outras máquinas. Eles ficam abertos por um tempo para serem vistos e depois fecham como **registrado**, nunca como "voltou ao normal".

## Relatórios de disponibilidade

```sh
curl "https://epiak.example.com:8443/api/v1/availability?host=web1&from=2026-09-01T00:00:00Z&to=2026-10-01T00:00:00Z" \
  -H "Authorization: Bearer $TOKEN"
```

Use `host=<name>` para um host (seu ping) ou `check=<id>` para uma checagem. A resposta contém:

| Campo | Significado |
|---|---|
| `availability_percent` | up ÷ (up + down) |
| `up_s`, `down_s` | tempo ativo e inativo, em segundos |
| `maintenance_s` | tempo em manutenção |
| `no_data_s` | tempo em que o Epiak não verificou: não estava em execução ou a checagem ainda não existia |
| `incidents` | os incidentes do período |

Por padrão, o tempo em manutenção é excluído da porcentagem e relatado separadamente; com
`include_maintenance=true`, falhas durante a manutenção contam como inatividade como qualquer outra. O tempo sem dados nunca conta como ativo ou inativo.

A disponibilidade é exata em qualquer idade: ela é calculada a partir de somas que o histórico de longo prazo mantém exatamente, por mais grosseira que tenha se tornado a resolução armazenada.
