# Imagens no chat

O armazenamento de imagens usa um bucket privado do Cloudflare R2. Configure no ambiente da API `R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` e `R2_BUCKET`; as credenciais precisam permitir leitura, gravação, listagem e exclusão no bucket. Sem `R2_BUCKET`, os endpoints de imagens permanecem indisponíveis.

As opções `UPLOAD_MAX_BYTES`, `UPLOAD_VIEW_TTL` e `UPLOAD_QUOTA_BYTES` são opcionais. Os padrões são 8 MiB por imagem, URL válida por 24 horas e 1 GiB por usuário. O limite por imagem não pode exceder 8 MiB e o tempo da URL deve ficar entre 1 segundo e 24 horas.

Antes de disponibilizar o frontend com imagens, aplique as migrações e publique a API configurada. URLs assinadas continuam válidas até expirarem ou o objeto ser removido. Uma tarefa periódica remove imagens abandonadas e tenta novamente exclusões que falharam.
