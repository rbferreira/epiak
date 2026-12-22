# Backups, restauração e mudança para outra máquina

Todo arquivo de backup é criptografado com uma senha, no formato aberto [age](https://age-encryption.org): você pode abrir um sem o Epiak.

## Backups automáticos

Ativado por padrão: todos os dias, o Epiak faz backup de sua configuração e histórico (não das métricas, para que o disco nunca encha) em `backups/` no diretório de dados, mantendo os últimos 7. Frequência (`hourly`, `daily`, `weekly`), cópias retidas, diretório e ativação/desativação são configurações.

Eles usam a **senha de backup automático**, exibida uma única vez na primeira inicialização. Um administrador pode definir uma nova (`PUT /api/v1/settings/backup-password`); ela nunca mais é mostrada. Backups posteriores usam a nova senha; os anteriores ainda exigem a antiga.

Uma falha no backup automático (disco cheio, diretório sem permissão de escrita) aparece em `GET /api/v1/status` até o próximo sucesso.

Os backups automáticos ficam no mesmo disco do Epiak: protegem contra erros e corrupção, não contra a perda do disco. Para isso, ligue uma cópia externa.

## Cópia externa

Em Configurações › Backups › Cópia externa, o Epiak envia uma cópia de cada backup automático e manual para um bucket compatível com S3 (AWS S3, MinIO, Backblaze B2, Cloudflare R2, Garage) ou um diretório SFTP, logo depois de gravá-lo aqui. O arquivo é o mesmo backup criptografado, então o destino nunca vê seus dados abertos. As cópias automáticas lá são mantidas no mesmo número que aqui; as manuais ficam até você removê-las. Uma cópia que falha nunca mexe no backup local: a tela mostra o último resultado e o Epiak abre um incidente sobre si mesmo. **Testar** grava um arquivo pequeno lá e o remove.

- **S3:** endpoint, região (vazia: `us-east-1`), bucket, prefixo opcional, chave de acesso e chave secreta. Deixe os endereços no estilo caminho ligados para MinIO, Garage e a maioria dos serviços próprios. Cada cópia é um envio único, de até 5 GiB.
- **SFTP:** host, porta, usuário, uma senha ou uma chave privada sem senha, o diretório remoto e a impressão digital da chave do host do servidor. Não há confiança no primeiro uso: deixe a impressão digital vazia, aperte **Testar** para lê-la, confira no servidor (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) e então use.

O segredo (a chave secreta, a senha ou a chave privada) fica criptografado, nunca é mostrado de novo e fica fora das exportações de configuração.

O destino das cópias é definido em **Configurações → Backups**, conectado como administrador: um token de API não pode alterá-lo (nem baixar ou restaurar um backup), pois só isso já deixaria o banco inteiro sair da máquina. Para um bucket do MinIO, crie-o antes (`mc mb local/epiak-backups`).

Para restaurar a partir do destino, baixe o arquivo (`mc cp`, `aws s3 cp`, `sftp`) e restaure como abaixo.

## Backups manuais

Escolha as partes (a configuração é sempre incluída) e uma senha para este arquivo:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/backups/estimate -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"parts": ["config", "history", "metrics"]}'
curl -X POST https://epiak.example.com:8443/api/v1/backups -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"parts": ["config", "history", "metrics"], "password": "a long password"}'
```

O backup é executado em segundo plano enquanto o Epiak continua funcionando; `GET /api/v1/backups/<id>` mostra seu estado. O arquivo é baixado em **Configurações → Backups** (`GET /api/v1/backups/<id>/download` exige uma sessão conectada, não um token).

## Restaurando e movendo para uma nova máquina

Na nova máquina, inicie o Epiak, faça login como `admin` com a senha de uso único do log (ou `EPIAK_ADMIN_PASSWORD`), escolha sua senha e então restaure em **Configurações → Backups**. A restauração é recusada até a primeira senha ser trocada, e nunca é aceita de um token de API. Com o cookie e o token CSRF de uma sessão conectada:

```sh
curl -X POST https://new.example.com:8443/api/v1/restore -b cookies -H "X-Epiak-CSRF: $CSRF" \
  -F password='the backup password' -F confirm=true -F file=@epiak-manual-20261014T053010Z-12.epiak-backup
```

O Epiak verifica a senha, a soma de verificação de cada arquivo e a versão antes de alterar qualquer coisa. Depois, ele reinicia e inicia com os dados restaurados. Faça login com as contas restauradas.

A restauração exige `-F confirm=true`. O Epiak primeiro faz um backup do estado atual e mantém os arquivos substituídos em `pre-restore-<time>/` no diretório de dados. Um backup sem histórico mantém o histórico da própria instalação; um backup sem métricas mantém as métricas dela.

Um backup de uma versão mais recente do Epiak é recusado: atualize primeiro.

## Abrindo um backup sem o Epiak

```sh
age -d -o backup.tar epiak-manual-20261014T053010Z-12.epiak-backup   # asks for the password
tar -tf backup.tar
```

O arquivo contém `epiak.db` (SQLite), `secret.key`, as métricas se foram selecionadas, e
`manifest.json`.

## Antes que uma atualização altere o banco de dados

Quando uma nova versão altera a estrutura do banco de dados, ele primeiro salva o banco de dados, criptografado com a senha automática de backup, como `epiak-pre-migration-<time>.epiak-backup`. Não há como desfazer essa ação além de realizar a restauração desse arquivo.
