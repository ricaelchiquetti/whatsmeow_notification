# WhatsApp Notifier

Monitora grupos/canais do WhatsApp (via [whatsmeow](https://github.com/tulir/whatsmeow)) e, quando uma mensagem contém uma palavra-chave configurada, envia um alerta para o seu próprio chat.

## Subir

```bash
docker compose up -d
docker compose logs -f
```

Abra <http://localhost:8080>. Se a porta 8080 estiver ocupada: `HOST_PORT=8099 docker compose up -d`.

Sessão e configurações ficam em `./data/whatsmeow.db` (volume) e sobrevivem a restarts.

## Usar

1. **Conexão:** escaneie o QR em *WhatsApp > Aparelhos conectados > Conectar aparelho*. O QR renova sozinho. O botão "Desconectar / resetar sessão" faz logout e gera novo QR.
2. **Destinatários:** lista de números (com DDI, ex. `5511999999999`) que recebem cada alerta, por exemplo você e um amigo. Lista vazia = só o seu próprio número. Para receber também, adicione o seu número à lista. "Enviar teste para todos" valida.
3. **Palavras-chave:** adicione, ative/desative, remova. Match case-insensitive; por padrão *contém* (`ram` casa com `program`), ou marque *palavra inteira*.
4. **Grupos e canais:** marque os monitorados (canais que você segue aparecem na lista). Também dá para adicionar um JID manualmente.

Tudo vale em tempo real, sem reiniciar.

## Comportamento

- Ignora suas próprias mensagens e chats não marcados.
- Lê texto, texto estendido e legendas de imagem/vídeo/documento.
- Dedup: a mesma mensagem no mesmo chat não gera novo alerta por 10 min.
- Alerta traz origem, palavra encontrada e trecho (até 500 caracteres).
- Reconexão automática com backoff (embutida no whatsmeow). Logs no console com prefixos `[wa]`, `[qr]`, `[alerta]`, `[web]`.

## Segurança

- A porta é publicada só em `127.0.0.1`. **Quem acessa a UI controla sua conta do WhatsApp.**
- Para expor na rede, defina `UI_PASSWORD` (e opcionalmente `UI_USER`) em um `.env` (veja `.env.example`) e use HTTPS via proxy reverso.
- Escritas na API exigem `Content-Type: application/json` (bloqueia CSRF por formulário).
- Aviso: o whatsmeow é um cliente não oficial; o WhatsApp pode restringir números que o usem.

## Desenvolvimento

```bash
go test ./...
DATA_DIR=./data go run .
```

## Limitações conhecidas

- Mensagens ao vivo de canais dependem de `NewsletterSubscribeLiveUpdates`, renovado a cada 10 min. Se algum canal não alertar, confira os logs `[canal]`.
- Sem regex, histórico de alertas ou multi-conta.
