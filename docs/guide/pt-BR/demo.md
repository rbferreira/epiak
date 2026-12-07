# Experimentando o Epiak com dados gerados

`epiak demo` inicia o Epiak num homelab inventado com meses de histórico, para você explorar antes de instalar ou tirar capturas de tela que parecem uma instalação real.

```sh
make ui && go build -o epiak ./cmd/epiak
./epiak demo                       # 3 meses de histórico, http://127.0.0.1:8080
./epiak demo --months 12 --listen 127.0.0.1:9090 --data-dir ./demo-data
```

Ele mostra o endereço e uma senha de administrador, exibida uma vez só. O resto é o servidor normal: visão geral, incidentes, gráficos até o histórico inteiro, disponibilidade, manutenção, conhecimento, painéis, configurações.

- **Inventado e reproduzível.** Dezoito hosts (um cluster Proxmox VE de dois nós com seus convidados, um servidor Coolify com três aplicações, um NAS, um gateway, uma máquina Windows, serviços) com checagens HTTP, TCP, ping, DNS e de certificado, dependências, rótulos, um painel, janelas de manutenção passadas e incidentes: oscilações curtas, uma queda longa e um ainda aberto. A mesma semente gera o mesmo histórico, então as capturas podem ser refeitas.
- **Nada sai da máquina.** Nomes e endereços são reservados para documentação (`example.com`, `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`); as checagens são respondidas pelo roteiro e o download do agente é pulado. Novas amostras continuam chegando, então os gráficos se movem.
- **Temporário, a menos que você guarde.** Sem `--data-dir` os dados ficam num diretório temporário removido quando a demonstração para (Ctrl+C). Com ele, o diretório fica; rode a demonstração de novo num diretório vazio.
- **HTTP simples num endereço local.** A demonstração não tem certificado; mantenha `--listen` em `127.0.0.1`.

Gerar três meses leva cerca de meio minuto e uns 100 MB em disco; `--months` vai de 1 a 12. Toda tela mostra uma linha dizendo que os dados são gerados.

## O que olhar

A demonstração foi feita para que o que diferencia o Epiak apareça nos primeiros cinco minutos. Tudo abaixo é produzido pelo próprio produto a partir dos dados gerados, não desenhado para a demonstração.

- **Hosts**: a lista é agrupada por onde as coisas rodam: o cluster `homelab` com seus nós e convidados, a instância Coolify `apps` com seu servidor e aplicações, e as máquinas avulsas. Abra um convidado (`git1`): os gráficos do hipervisor, "roda em" e a temperatura do nó.
- **Dispositivos encontrados** e **Mapa da rede**: uma varredura da rede doméstica. Dois pontos de acesso, uma impressora, uma TV e um celular ainda não são monitorados, cada um com a checagem que o Epiak sugere pelas portas abertas; dois dispositivos não foram identificados e aparecem como novos. No mapa, as formas distinguem os tipos e só o incidente aberto tem cor.
- **Incidentes**: abra `git1/http`. A **causa provável** é uma alteração feita na checagem minutos antes e a memória do host fora da faixa dos últimos sete dias; **O que sabemos** diz o que resolveu **da última vez**. A queda do hipervisor (`pve1`, no passado) é um incidente só, com cada convidado e checagem afetados listados nele; `sensor1` está oscilando, então seu incidente é instável.
- **Conhecimento**: entradas confirmadas de todos os tipos e uma **fila de revisão** com rascunhos que o Epiak escreveu de incidentes resolvidos.
- Os **gráficos** de um host mostram marcas de incidentes, janelas de manutenção e mudanças de configuração. A **visão geral** mostra uma **previsão** ("`docker1` chega a 90 % em cerca de 6 dias") e a **nota de saúde** com a conta: `docker1` responde, e perde pontos pelos problemas abertos nele.
- **Manutenção**: uma janela em andamento, uma planejada e várias encerradas.
- **Agentes**: `nas1` tem um agente antigo que parou de falar há semanas; os outros reportam, então seus hosts continuam mostrando dados.
- **Contêineres**: quatorze contêineres em `docker1` e `git1`: um proxy reverso, dois bancos de dados, as aplicações do Coolify, um projeto Compose e alguns processos de trabalho. Cada visão tem algo: um contêiner está sem saúde, um que deve existir sempre sumiu (o incidente dele está aberto), um foi parado de propósito. Abra `image-resizer` (reiniciou três vezes na semana passada) e `report-builder` (encerrado por falta de memória há quatro dias: uma marca nos gráficos e a causa provável de um incidente já resolvido).
- **A página de um host** (`docker1`): **Verificações de saúde** com atualizações pendentes (algumas de segurança), uma reinicialização esperando, swap e relógio; **Portas e firewall** com as portas que o host escuta desde o início, um firewall ligado, uma porta desativada por `admin`, uma só no loopback e uma porta nova publicada por um contêiner (`8080`), alcançável pelo servidor e não desativada, com o incidente aberto.
- **De vários lugares**: a checagem `web1/http` roda a partir do servidor e do agente de `offsite1`; numa noite o agente viu o site falhar por nove minutos e o servidor não, então nada abriu. `offsite1` mostra o que o arquivo de pontos de vista dele permite.
- **Assistência de IA, sem provedor**: abra `git1/http` de novo. Ao lado da causa pelas regras há uma resposta "Escrito por demo-canned-answer": um resumo e quatro afirmações, cada uma seguida dos fatos em que se apoia (os incidentes anteriores, a entrada de conhecimento, o gráfico que mudou, a alteração na checagem), e "1 afirmação sem fato deixada de fora". É uma resposta pronta gravada pela demonstração, lida e conferida pelo mesmo código que lê a de um modelo; nenhum provedor está configurado, nada é enviado, e Configurações › IA e o limite mensal mostram nada gasto, o que é verdade.
- **Acompanhando a correção**: `admin` assumiu `git1/http` e está acompanhando a correção ("0 de 15 até agora" enquanto ainda falha, com o que foi feito); a resposta propõe outra condição para acompanhar no lugar. O incidente do banco de dados da semana passada (`db1/postgres`) tem uma correção que **se sustentou**: a linha do tempo diz isso, e o rascunho de conhecimento que o Epiak escreve para ele também.
- **Páginas de status** e **Painéis**: uma página publicada em `/status` e um painel na parede.
- **Velocidade da internet**: uma checagem contra um plano de 500/100 Mbit/s, semanas de medições e uma noite abaixo do plano.

Toda checagem tem um estado desde os primeiros segundos. Os contêineres, as portas e os fatos dos agentes entram pelos mesmos armazenamentos por onde passam os relatórios do agente (com data no passado, então o primeiro relatório é a base e uma porta posterior é "nova"); nenhum agente roda, e a demonstração mantém reportando os que cadastrou.

O cluster e a instância Coolify são guardados como os seus seriam, mas os leitores deles nunca rodam na demonstração: a demonstração faz o que eles fariam (sincronizar o inventário, escrever as séries) a partir do roteiro gerado, então nada sai da máquina.
