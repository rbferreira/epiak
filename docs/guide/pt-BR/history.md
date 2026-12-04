# Por quanto tempo os dados são mantidos

Você define dois números (`PATCH /api/v1/settings`):

| Configuração | Padrão | Intervalo |
|---|---|---|
| `raw_retention_days` (D) | 15 | 1 a 90 |
| `total_retention_days` (R) | 1825 (cinco anos) | D a 1825 |

As amostras são mantidas como coletadas por D dias. Depois disso, o detalhe diminui em etapas: 1 minuto, 5 minutos, 15 minutos, 30 minutos, 1 hora, 2 horas, 4 horas, 8 horas, 1 dia. Com os padrões:

| Idade (dias) | Resolução |
|---|---|
| 0 – 15 | como coletado |
| 15 – 26 | 1 min |
| 26 – 44 | 5 min |
| 44 – 74 | 15 min |
| 74 – 127 | 30 min |
| 127 – 216 | 1 h |
| 216 – 368 | 2 h |
| 368 – 628 | 4 h |
| 628 – 1070 | 8 h |
| 1070 – 1825 | 1 dia |

Cada etapa mantém o mínimo, máximo, soma e contagem dos gauges, além do aumento e último valor dos counters. Assim, picos permanecem visíveis e totais continuam exatos em qualquer idade: `max_over_time` sobre um dia de três anos atrás retorna o pico real daquele dia, e `increase` retorna o crescimento real, incluindo reinícios de counter. Funções que precisam de todas as amostras brutas (`irate`, `changes`, `resets`, `quantile_over_time` e algumas outras) são aproximadas sobre dados resumidos, e a resposta inclui um aviso informando isso.

Uma série coletada com frequência igual ou menor que a resolução da etapa (a cada 60 s, na etapa de 1 minuto) mantém suas amostras inalteradas durante essa etapa.

Os resumos são criados a cada dez minutos. Nada é excluído antes que seu resumo exista, então um job atrasado adia a exclusão em vez de perder dados. `GET /api/v1/status` mostra o uso de disco, os dados mantidos em cada resolução, além da fila pendente e última execução bem-sucedida do job de resumo.

O histórico (o log de auditoria, os registros de chamadas de IA e os incidentes resolvidos, com seus eventos, notificações e vínculos com a base de conhecimento) segue a retenção total ou seu próprio `history_retention_days`, de 30 a 1825 (num arquivo de configuração, 0 quer dizer "seguir a retenção total", e deixar a chave de fora mantém o ajuste atual). Incidentes abertos nunca são apagados, e uma notificação ainda não enviada mantém o seu incidente. O histórico dos agentes (lacunas informadas, execuções de ação e atualizações de agente já concluídas) segue o mesmo ajuste, e um host removido leva o seu histórico de agente junto: um host criado depois com o mesmo nome começa limpo.
