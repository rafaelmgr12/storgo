# Nós de armazenamento (protótipo v0.2)

Cada nó tem um diretório próprio e um identificador aleatório persistido em
`node-id`. Crie um nó com `node.New(root, "127.0.0.1:0")` e finalize-o com
`Close`. `Put` grava um objeto localmente e devolve seu identificador;
`Replicate(ctx, endereco, id)` envia-o a um par explícito; `Fetch(ctx,
endereco, id)` busca-o e verifica o conteúdo antes de publicá-lo localmente.
`Get` devolve um leitor que o chamador precisa fechar.

As mensagens de controle usam frames versionados. Cada conexão atende uma
requisição, e os bytes de objetos seguem o cabeçalho de controle. A transferência
tem limite de 64 MiB por objeto, tempo limite de 30 segundos e até 32 conexões
de entrada simultâneas por nó. `context` permite cancelar chamadas de saída.
Uma replicação só retorna sucesso após confirmação da gravação pelo destino.

O identificador não autentica o nó: qualquer pessoa com acesso à porta pode
fazer requisições e se apresentar como outro nó. Execute apenas em rede confiável.
Não há descoberta automática, TLS, autorização, reconciliação de réplicas,
retentativas automáticas ou migração dos dados antigos. A API ainda não está
integrada ao executável existente. Não use como serviço exposto à internet.
