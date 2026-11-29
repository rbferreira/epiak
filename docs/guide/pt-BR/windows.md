# Monitorando máquinas Windows

O Epiak ainda não tem agente para Windows (um agente nativo precisa de uma decisão própria, veja o backlog). O que funciona hoje é o exporter da comunidade, o [windows_exporter](https://github.com/prometheus-community/windows_exporter): ele escuta na porta 9182, o Epiak coleta dele como de qualquer exporter, e o pacote de monitoramento **Windows** dá ao host seus gráficos e limites.

Um host Windows ganha: CPU, memória, unidades, tráfego de disco e de rede, serviços que deveriam estar rodando e não estão, tempo ligado e tempo ligado. Ele guarda cerca de 80 séries em vez das 4.000 ou mais que o exporter oferece.

## 1. Instalar o windows_exporter

Use a versão **0.32 ou mais nova**: o pacote lê os nomes que essa versão envia (`windows_cpu_time_seconds_total` para a CPU, `windows_system_boot_time_timestamp` para a inicialização), que versões anteriores escreviam de outro jeito.

Baixe o `.msi` da sua arquitetura na página de releases do exporter e instale-o em um prompt elevado, informando os coletores:

```powershell
msiexec /i windows_exporter-0.32.1-amd64.msi ENABLED_COLLECTORS="cpu,logical_disk,memory,net,os,service,system" LISTEN_PORT=9182 /qn
```

| Coletor | O que o pacote lê |
|---|---|
| `cpu` | tempo de CPU por núcleo |
| `memory` | memória física total e disponível |
| `logical_disk` | tamanho, espaço livre, bytes lidos e escritos por unidade |
| `net` | bytes de entrada e saída por adaptador |
| `service` | quais serviços estão parados e como iniciam |
| `system` | hora da inicialização, fila do processador |
| `os` | a versão do Windows |

O exporter envia um estado e um modo de início para cada serviço (cerca de 13 séries cada, 245 serviços em uma máquina Windows 11), e um serviço parado custa o mesmo que um em execução. O pacote guarda os que importam em um servidor: o log de eventos, o spooler de impressão, a hora, o WinRM, o cliente DNS, o cliente DHCP, o compartilhamento de arquivos, o firewall, o agendador de tarefas, a área de trabalho remota, o IIS, o SQL Server, o MySQL, o PostgreSQL, o Docker, o Hyper-V, os serviços de domínio, o SSH e o próprio windows_exporter. Os demais serviços não são guardados, então não abrem incidente; a lista faz parte do pacote e cresce com ele.

### O firewall

O MSI abre a porta para toda a rede por padrão. Feche isso e deixe entrar só o endereço do Epiak:

```powershell
Get-NetFirewallRule -DisplayName "windows_exporter*" | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "windows_exporter (Epiak)" -Direction Inbound -Protocol TCP `
  -LocalPort 9182 -RemoteAddress 192.0.2.5 -Action Allow
```

Use o endereço de onde o Epiak alcança a máquina (o do servidor, não o do navegador). O windows_exporter fala HTTP puro e não tem login por padrão; mantenha-o atrás dessa regra.

## 2. Adicionar o alvo no Epiak

Na tela **Alvos de coleta** das configurações, adicione um alvo para `http://<endereço da máquina>:9182/metrics`, **ligado ao host**. Crie o host antes, se ele ainda não existir. Ou pela API:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/targets -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{
    "name": "srv-app01-windows",
    "url": "http://192.0.2.20:9182/metrics",
    "host": "srv-app01",
    "interval_s": 60
  }'
```

## 3. O que aparece

Em um ou dois minutos a página do host diz **Pacote: Windows (escolhido pelo Epiak)**, e o host ganha os gráficos e limites abaixo. Os números de CPU, memória e unidade mais cheia da visão geral funcionam como em qualquer host.

- **Gráficos**: CPU ocupada, memória em uso, unidades (espaço usado), disco lido e escrito, rede de entrada e saída e tempo desde a inicialização.
- **Limites**, ajustáveis na página do host como os do Linux:

| Limite | Abre um incidente quando | Por | Severidade |
|---|---|---|---|
| Sistema de arquivos usado | uma unidade está mais de 90% cheia | 5 min | média |
| Memória disponível | menos de 5% da memória está disponível | 10 min | alta |
| CPU ocupada | a CPU está mais de 95% ocupada | 15 min | média |
| Serviço parado | um serviço configurado para iniciar sozinho está parado | 5 min | alta |

O windows_exporter não tem coletor de temperatura, então o pacote Windows não tem gráfico nem limite de temperatura. Uma máquina virtual mostra a temperatura da máquina em que roda (a cadeia de hospedagem, como nos guests Linux). Um host com o agente do Epiak ou séries de node_exporter mantém o pacote Linux; um administrador pode escolher Windows manualmente na página do host.

## Limites

- O Epiak lê o que o exporter oferece a cada minuto; não há envio ativo, nem ações no host.
- Não há limites de pagefile, carga ou inodes: o Windows não tem média de carga nem inodes.
- Os nomes usados pelo pacote foram conferidos no windows_exporter 0.32.1 em uma máquina real. Se os nomes das métricas de um coletor mudarem em uma versão futura, os gráficos ficam vazios até o pacote ser atualizado; a tela **Explorar** mostra o que o exporter envia.
