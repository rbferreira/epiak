# O relatório de saúde e a verificação semanal

Duas mensagens que chegam sozinhas, ambas **desligadas até você ligar**, em
**Configurações › Relatório de saúde**. Cada uma vai para um canal de notificação à sua escolha, ou
só fica guardada como página em **Relatórios** (`/reports`) quando você não escolhe nenhum.

## O relatório de saúde

Escolha a frequência (todo dia, semana ou mês), o horário no fuso do Epiak e, para semanal ou
mensal, o dia da semana ou o dia do mês (1 a 28). Nesse horário o Epiak monta o relatório do período
que acabou de terminar e o envia. Ele traz:

- incidentes abertos, o tempo fora do ar e os objetos que mais falharam;
- quem assumiu os incidentes, e quantos ninguém assumiu;
- o que ainda está aberto agora;
- intermitência: objetos cuja correção não se sustentou por um dia;
- a disponibilidade de cada host (manutenção fora da conta, como em todo lugar), da menor para a maior;
- a verificação abaixo, como última seção (dá para deixar de fora).

Os números vêm dos mesmos dados de **Insights** e **Disponibilidade**; nenhum modelo escreve
número algum. Ligar o relatório começa daquele momento: nada é gerado para o passado. Depois de uma
queda, só o último relatório devido é gerado, não os do meio.

**Deixando coisas de fora.** Liste nomes de hosts, ou rótulos `chave=valor`, para ficarem de fora,
por exemplo o ambiente de testes. Os objetos do próprio Epiak ficam.

## A verificação semanal

Toda segunda-feira no horário escolhido, uma mensagem sobre o que está prestes a virar problema. Cada
item só aparece quando o Epiak já tem o dado; item vazio fica de fora, e sem nada a dizer a mensagem
diz isso em uma linha.

| Item | Quando entra |
|---|---|
| Certificados | o certificado de uma checagem TLS vence em até 30 dias (ou já venceu) |
| Discos | um sistema de arquivos passou de 90 % de uso, ou os últimos sete dias dizem que enche em até 30 dias |
| Backups do Proxmox | um convidado está há mais de 8 dias sem backup |
| Checagens desligadas | uma checagem está desligada |
| Manutenção esquecida | manutenção sem fim (ou longa) ligada há mais de 7 dias |
| Agentes | um agente roda versão diferente da do servidor |

Os limites são fixos. Backup **falhando** do Proxmox é lido como *sem backup há 8 dias*: é o que o
leitor guarda.

## Um resumo por modelo (opcional)

Com um provedor de IA definido e **Resumo do relatório de saúde** ligado em **Configurações › IA**,
um modelo escreve um resumo curto no topo do relatório, a partir dos números dele. A **Prévia** mostra
exatamente o que seria enviado. Sem isso nada muda, e uma chamada que falha ou demora nunca segura o
relatório: ele sai sem o resumo em poucos minutos, no máximo. A verificação sozinha nunca chama um modelo.

## Sob demanda

**Configurações › Relatório de saúde › Gerar um agora** gera o relatório ou a verificação do último
período completo, para você ver. Fica guardado como os outros, e só é enviado se você pedir.

## Em arquivo

As configurações ficam no arquivo de configuração em `health_report:` (fora enquanto tudo está
desligado), com os canais pelo nome, e nos backups. Cada mensagem também é um corpo de webhook com
`event` `report` ou `checkup`, a mensagem inteira em `text`, e sem `incident`.
