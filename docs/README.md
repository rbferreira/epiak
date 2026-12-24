# Documentation

Start with the [README](../README.md) ([em português](../README.pt-BR.md)). Every guide below has a
Brazilian Portuguese twin in [`guide/pt-BR/`](guide/pt-BR/).

## Getting started

| English | Português (Brasil) |
|---|---|
| [Trying Epiak with generated data](guide/demo.md) | [Demonstração](guide/pt-BR/demo.md) |
| [Installing and starting](guide/install.md) | [Instalação](guide/pt-BR/install.md) |
| [The web interface](guide/ui.md) | [Interface web](guide/pt-BR/ui.md) |
| [Accounts, two-factor sign-in and sessions](guide/accounts.md) | [Contas, login em duas etapas e sessões](guide/pt-BR/accounts.md) |
| [Install with an AI assistant](../INSTALL-WITH-AI.md) | |

## Collecting and checking

| English | Português (Brasil) |
|---|---|
| [Collecting metrics and using Grafana](guide/collecting.md) | [Coleta e Grafana](guide/pt-BR/collecting.md) |
| [Checking hosts and services](guide/checks.md) | [Checagens](guide/pt-BR/checks.md) |
| [The Linux agent](guide/agent.md) | [Agente Linux](guide/pt-BR/agent.md) |
| [Local checks and actions](guide/actions-and-local-checks.md) | [Checagens locais e ações](guide/pt-BR/actions-and-local-checks.md) |
| [Monitoring packages and Proxmox VE](guide/packages.md) | [Pacotes e Proxmox VE](guide/pt-BR/packages.md) |
| [Coolify](guide/coolify.md) | [Coolify](guide/pt-BR/coolify.md) |
| [Docker containers](guide/docker.md) | [Contêineres Docker](guide/pt-BR/docker.md) |
| [Windows](guide/windows.md) | [Windows](guide/pt-BR/windows.md) |
| [Network discovery](guide/discovery.md) | [Descoberta de rede](guide/pt-BR/discovery.md) |
| [Plugins](guide/plugins.md) | [Plugins](guide/pt-BR/plugins.md) |

## Incidents and what Epiak knows

| English | Português (Brasil) |
|---|---|
| [Incidents and notifications](guide/incidents.md) | [Incidentes e notificações](guide/pt-BR/incidents.md) |
| [Maintenance and availability](guide/maintenance-and-availability.md) | [Manutenção e disponibilidade](guide/pt-BR/maintenance-and-availability.md) |
| [The probable cause, AI and MCP](guide/ai.md) | [Causa provável, IA e MCP](guide/pt-BR/ai.md) |
| [Epibot: an agent to ask, and to look into a host](guide/epibot.md) | [Epibot: um agente para perguntar e olhar dentro de um host](guide/pt-BR/epibot.md) |
| [The health report and the weekly check-up](guide/health-report.md) | [Relatório de saúde](guide/pt-BR/health-report.md) |
| [Public status pages](guide/status-pages.md) | [Páginas de status](guide/pt-BR/status-pages.md) |

## Operating

| English | Português (Brasil) |
|---|---|
| [How long data is kept](guide/history.md) | [Retenção](guide/pt-BR/history.md) |
| [Backups, restore and moving](guide/backups.md) | [Backups](guide/pt-BR/backups.md) |
| [Keeping the configuration in a file](guide/configuration-files.md) | [Configuração em arquivo](guide/pt-BR/configuration-files.md) |

## Decisions, design and plugins

- [Architecture decisions](decisions/) (ADRs, in English): why Epiak is built the way it is, with the
  [resource budget](decisions/0011-set-the-resource-budget.md).
- [What makes Epiak different](what-makes-epiak-different.md) and the [backlog](backlog.md).
- [Planted text: the test behind the README's AI paragraph](planted-text-test.md).
- [The visual language](design/DESIGN.md): tokens, square corners, colour only on what is open.
- [Writing a plugin](plugins/guide.md) ([em português](plugins/pt-BR/guide.md)) and its
  [manifest schema](plugins/epiak.plugin.v1.schema.json).
- [Constitution](../.specify/memory/constitution.md) and [specifications](../specs/): how a feature is
  written down before it is built.
