# Mantendo a configuração em um arquivo

O banco de dados é onde a configuração do Epiak reside, e a API é como ela é alterada. Um arquivo YAML é um snapshot opcional, para controle de versão ou para configurar outra instalação.

Exportar e importar exigem um administrador conectado: o arquivo é a configuração inteira, então um token de API é recusado (`403 session_required`). No navegador, isso fica em **Configurações → Avançado**; com `curl`, use o cookie e o token CSRF de uma sessão (de `POST /api/v1/auth/login`), como abaixo.

## Exportação

```sh
curl -b cookies https://epiak.example.com:8443/api/v1/config/export > epiak.yaml
```

```yaml
apiVersion: epiak/v1
kind: Configuration
settings:
  raw_retention_days: 15
  total_retention_days: 1825
  …
targets:
  web-01:
    url: http://192.0.2.10:9100/metrics
    interval_s: 60
    timeout_s: 10
    filter:
      mode: drop
      patterns: [node_systemd_*]
    auth:
      kind: bearer
      secret:
        secret: targets/web-01/auth
```

O arquivo não contém usuários, histórico, diretório de backup nem valores de segredos: um segredo aparece como um espaço reservado que mantém o valor armazenado na importação.

## Importação

Primeiro, veja o que mudaria; nada é aplicado ainda:

```sh
curl -X POST -b cookies -H "X-Epiak-CSRF: $CSRF" -H 'Content-Type: application/yaml' \
  --data-binary @epiak.yaml https://epiak.example.com:8443/api/v1/config/import/preview
```

A resposta lista os objetos `added`, `changed` (com os campos que diferem) e `removed`, os secrets que um novo alvo ainda precisa e um `diff_hash`. Aplique com esse hash; se algo mudar nesse intervalo, a aplicação é recusada e você deve visualizar novamente:

```sh
curl -X POST -b cookies -H "X-Epiak-CSRF: $CSRF" -H 'Content-Type: application/yaml' \
  --data-binary @epiak.yaml \
  "https://epiak.example.com:8443/api/v1/config/import/apply?diff_hash=<hash>"
```

- Alvos ausentes no arquivo são mantidos, a menos que você adicione `remove_missing=true` em ambas as chamadas.
- Um novo alvo que precise de um secret recebe o valor no lugar do placeholder: `secret: the-token`.
- Tudo é aplicado em uma única transação: um objeto inválido ou qualquer falha não altera nada.

## Editando no navegador

Administradores também encontram a configuração inteira em **Configurações → Avançado → Configuração
em YAML**. A página traz o mesmo documento da exportação, em um editor. **Pré-visualizar** mostra o que
o texto adicionaria, mudaria e removeria, com a mesma nota sobre secrets; **Aplicar** importa
exatamente o texto visualizado, com a mesma regra de tudo ou nada. Ao editar o texto, a pré-visualização
é descartada, então Aplicar só é oferecido para um texto visualizado. Um erro de sintaxe ou um campo
desconhecido indica a linha. Sair da página descarta o texto que não foi aplicado.
