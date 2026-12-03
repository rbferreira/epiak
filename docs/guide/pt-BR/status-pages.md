# Páginas de status públicas

Uma página de status mostra alguns serviços que você escolhe a quem não tem login no Epiak: família,
equipe, cliente. **Nada é público por padrão.** Uma página só existe depois que um administrador a
publica em **Gráficos → Páginas de status** (a terceira aba de Gráficos, ao lado de *Meus gráficos* e
*Painéis*; o endereço antigo `/settings/status-pages` leva para lá); publicar, alterar, renovar o link e revogar ficam
todos no log de auditoria.

## O que a página mostra

Para cada objeto escolhido (um host, uma verificação ou uma etiqueta), a página mostra somente:

- o **nome que você digitou para ele**, nunca o nome do host, o endereço, as etiquetas ou o nome da verificação;
- o **estado**: operacional, degradado, fora do ar, em manutenção ou desconhecido;
- a **disponibilidade nos últimos 90 dias**, numa faixa de blocos diários (dias UTC) com a porcentagem.
  O tempo em manutenção fica de fora, como no relatório de disponibilidade;
- os **incidentes abertos**: um título montado com o nome que você digitou e quando cada um começou.

Uma etiqueta é uma linha para todos os hosts que a têm: todos fora é fora do ar, alguns fora é
degradado; os hosts nunca são nomeados. Uma página tem até 30 linhas; podem existir 20 páginas ativas.

## O link

A página fica em `<endereço público>/status/<segredo>`. O segredo tem 256 bits aleatórios, aparece
**uma vez** ao publicar (ou ao apertar *Novo link*) e é guardado só como hash. Quem tiver o link lê a
página quantas vezes quiser, até você apertar *Novo link* (o antigo para na hora) ou *Revogar* (o link
para na próxima requisição). Defina o endereço público do Epiak nas configurações do servidor para o
link usá-lo.

## Aberta sem segredo

Uma página também pode ser servida em `<endereço público>/status`, sem segredo, mas só se você ligar
*Também aberta em /status*. Só uma página pode ser. Quem alcançar o Epiak poderá lê-la.

## Limites

As rotas públicas aceitam 30 requisições por minuto por endereço (a seguinte recebe `429` com
`Retry-After`), respondem com `Cache-Control: no-store` e `X-Robots-Tag: noindex`, não definem cookie e
calculam uma página no máximo uma vez por minuto. Uma página que não existe, foi revogada ou tem o
segredo errado responde o mesmo `404`.

## No arquivo de configuração

As páginas ficam no arquivo em `status_pages`, com o nome como chave, `open` e `entries`. O segredo do
link nunca está no arquivo: uma página criada por importação fica sem link até você apertar *Novo link*.
