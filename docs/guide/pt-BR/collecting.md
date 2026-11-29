# Coletando métricas e usando o Grafana

O Epiak realiza a coleta de qualquer exporter que use o formato Prometheus (texto ou OpenMetrics), como o node_exporter. Todas as operações abaixo são chamadas REST; um token de API para scripts é obtido via `POST /api/v1/tokens` e exibido apenas uma vez.

## Adicionando um alvo

```sh
curl -X POST https://epiak.example.com:8443/api/v1/targets -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{
    "name": "web-01",
    "url": "http://192.0.2.10:9100/metrics",
    "interval_s": 60,
    "labels": {"site": "lab"},
    "filter": {"mode": "drop", "patterns": ["node_systemd_*", "node_network_*_drop_total"]}
  }'
```

- `name` identifica o alvo e não pode ser alterado; toda série recebe `job="<name>"` e
  `instance="<host:port>"`.
- `filter` mantém ou descarta séries pelo nome da métrica antes do armazenamento; `*` corresponde a qualquer valor. Um node_exporter padrão produz cerca de dez vezes mais séries do que o essencial, e apenas o coletor systemd pode gerar mais do que todos os outros juntos.
- `series_limit` limita as séries que um único alvo pode adicionar (10.000 por padrão); o excedente é recusado e o status do alvo indica isso.
- Exporters protegidos por autenticação usam `"auth": {"kind": "basic", "username": "…", "secret": "…"}`
  ou `"auth": {"kind": "bearer", "secret": "…"}`. Os segredos são armazenados criptografados e nunca retornados.

`GET /api/v1/targets` mostra a integridade de cada alvo, a última coleta, as séries oferecidas e mantidas, além do último erro. O Epiak também coleta suas próprias métricas como o alvo integrado `epiak`.

## Consultas

O Epiak responde à API HTTP do Prometheus em `/prometheus`, com PromQL:

```sh
curl -H "Authorization: Bearer $TOKEN" \
  'https://epiak.example.com:8443/prometheus/api/v1/query?query=up'
```

As consultas são limitadas por um tempo limite, um limite de amostras e um número de consultas simultâneas (`GET` e `PATCH /api/v1/settings`); uma consulta que exceder o limite falha com um erro claro e não desacelera as demais.

Uma resposta de lista (`/series`, `/labels` e `/label/<nome>/values`) traz no máximo 10.000 itens quando a requisição não define `limit`, ou define `limit=0`. Uma resposta maior é cortada até esse número e traz uma entrada em `warnings` dizendo isso. Um `limit` positivo é respeitado como foi pedido.

As respostas adicionam um campo `epiak.resolutions` indicando quais dados responderam a cada parte do intervalo: amostras brutas ou um nível de resumo como `5m` ou `1d`.

## Grafana

Adicione uma fonte de dados **Prometheus**:

- URL: `https://epiak.example.com:8443/prometheus`
- Cabeçalho HTTP `Authorization` com valor `Bearer <read token>`
- Com certificado autoassinado, "Skip TLS verify", ou adicione o certificado do Epiak como CA

"Save & test", o navegador de métricas e os painéis funcionam sem plugin.

## Receber de outro Prometheus (remote write)

Um Prometheus que já existe pode mandar seus dados ao Epiak por remote write. Vem **desligado**:
ligue em Ajustes > Servidor > Remote write. Enquanto desligado, `POST /api/v1/write` responde 404.

1. Crie um token de API com escopo **leitura e escrita**, de um operador ou administrador
   (Ajustes > Tokens). O nome dele vira a *origem* dos dados. O Epiak ainda não tem escopo só de
   escrita: use um token só para isso.
2. Na configuração do Prometheus:

   ```yaml
   remote_write:
     - url: https://epiak.example.com:8443/api/v1/write
       authorization:
         credentials: <token>
   ```

O que o Epiak faz com isso:

- Toda série recebe o rótulo `remote_source="<nome do token>"`, então nunca colide com as séries do
  próprio Epiak. Um rótulo `host` ou `node` que o remetente tinha fica como `exported_host` /
  `exported_node`, para nunca ser lido como um host do Epiak. `job` e `instance` ficam como vieram.
- Cada origem pode manter no máximo **10.000 séries ativas** (uma série fica ativa por dez minutos
  depois da última amostra); mude na mesma seção. Amostras de séries novas além do limite são
  recusadas e contadas, as séries que já estão lá continuam sendo guardadas, e a resposta é `400
  remote_write_capped`, que o Prometheus registra e não repete.
- Ajustes > Servidor mostra, por origem, as séries ativas contra o limite, amostras por segundo,
  amostras guardadas e recusadas, e a hora da última escrita (contadas desde que o Epiak iniciou).
- Só amostras numéricas são guardadas. Histogramas nativos (contados), exemplars e metadados são
  ignorados; remote-write 2.0 recebe 415. Amostras mais velhas do que o armazenamento aceita, ou
  mais de dez minutos à frente, são descartadas.
