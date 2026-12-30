# ClamAV: antivírus das evidências (F14, 14.5)

Todo arquivo de evidência passa pelo `clamd`, o serviço do ClamAV, antes de ser guardado. Sem resposta dele, o arquivo é recusado. Concluir atividade só com comentário continua funcionando.

## 1. Linux (servidor)

Ubuntu ou Debian. O serviço usa cerca de 1 GB de memória, e mais durante a atualização das definições: reserve 2 GB livres.

```bash
sudo apt install clamav-daemon clamav-freshclam
systemctl status clamav-freshclam        # baixa as definições e as mantém em dia
ls /var/lib/clamav                       # espere aparecer main e daily antes de seguir
```

Em `/etc/clamav/clamd.conf`, confira ou acrescente:

```
LocalSocket /run/clamav/clamd.ctl
AlertEncryptedArchive yes
AlertExceedsMax yes
EnableVersionCommand yes
StreamMaxLength 25M
```

**`EnableVersionCommand` é obrigatório.** O pacote do Ubuntu 26.04 vem com ele em `false`. Sem ele, o PMO SI não sabe a versão das definições, conta o antivírus como sem resposta e recusa todo arquivo. Troque a linha que já existe, sem repetir a opção.

**Não ligue `TCPSocket`.** O protocolo do `clamd` não tem senha nem criptografia: quem alcança a porta usa e desliga o serviço. O socket local não fica exposto na rede.

```bash
sudo systemctl enable clamav-freshclam   # liga as atualizações também depois de reiniciar
sudo systemctl restart clamav-daemon
ls -l /run/clamav/clamd.ctl              # aparece depois de as definições carregarem, em até um minuto
```

O usuário do PMO SI precisa ler e escrever no socket. Se `LocalSocketMode` for `660`, inclua esse usuário no grupo `clamav` e reinicie o PMO SI:

```bash
sudo usermod -aG clamav <usuário do PMO SI>
```

Na configuração do PMO SI: `PMO_CLAMAV_ADDR=/run/clamav/clamd.ctl`. O servidor só aceita socket local ou endereço do próprio computador (`127.0.0.1` ou `::1`) e recusa subir com outro.

## 2. Desenvolvimento (WSL)

Os mesmos passos. Se o WSL estiver sem `systemd`, inicie os serviços com `sudo service clamav-freshclam start` e `sudo service clamav-daemon start`.

Sem `PMO_CLAMAV_ADDR`, o servidor sobe e avisa no log (`antivirus_not_configured`), mas nenhum arquivo é aceito.

Teste com o ClamAV de verdade, que confere os critérios de aceite pela tela (o EICAR é montado na hora e não fica no repositório):

```bash
PMO_TEST_CLAMAV_ADDR=/run/clamav/clamd.ctl go test ./internal/antivirus ./internal/itest
```

Sem essa variável, a parte com o ClamAV de verdade aparece como SKIP.

## 3. Conferir

- **Administração > Antivírus** mostra se o serviço responde, a versão e a data da última atualização das definições. Mais de 7 dias sem atualizar aparece como aviso: confira o `clamav-freshclam` e a saída para `database.clamav.net`.
- Pare o serviço (`sudo systemctl stop clamav-daemon.socket clamav-daemon`) e tente anexar um arquivo: a tela pede para tentar mais tarde e nada é guardado. Ligue de novo com `sudo systemctl start clamav-daemon.socket clamav-daemon`.

## 4. Evidências antigas

Depois da migração 0026, todo arquivo guardado antes fica sem download até ser verificado. O servidor começa ao subir e tenta de novo a cada 10 minutos, um arquivo por vez. Cada arquivo tem um resultado só, que não muda.

- Limpo: volta a poder ser baixado.
- Com ameaça, ZIP com senha, ZIP acima dos limites ou que não abre: fica bloqueado. O registro continua no projeto, e a trilha guarda o nome do arquivo, quem enviou e a ameaça ou o motivo.

## 5. Limites

- ZIP: até 1.000 arquivos, 3 níveis de ZIP dentro de ZIP e 100 MB depois de aberto. ZIP com senha é recusado.
- PDF com senha é aceito, e o ClamAV não vê todo o conteúdo dele.
- O ClamAV só acha ameaça conhecida: resultado limpo não garante que o arquivo é seguro.
- Verificação acima de 30 segundos conta como falta de resposta.
