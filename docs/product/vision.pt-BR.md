# Visão de produto do Storgo

[English](vision.md) · [Roadmap](../ROADMAP.md)

O Storgo quer transformar os dispositivos que a pessoa já possui em uma
nuvem pessoal. Ela escolhe onde guardar os arquivos e quem pode acessá-los.
A sincronização de pastas torna esse controle simples no dia a dia.

**Escopo atual.** A [v0.4](../ROADMAP.md#v04-completion-checks) armazena objetos
imutáveis e os copia entre dispositivos escolhidos explicitamente em uma rede
confiável. No [piloto da v0.5](../v0.5.md), um destino busca automaticamente
os objetos selecionados. Só o destino confirma o recebimento. A experiência
com pastas abaixo é uma proposta. HTTP e P2P ainda não oferecem autenticação
nem TLS.

## A primeira pergunta que precisamos responder

*Salvei um PDF no notebook enquanto o desktop estava desligado. Já posso fechar o notebook?*

Começamos com uma pessoa, dois computadores e uma pasta copiada em um
sentido. A meta é instalar o Storgo, conectar os dispositivos e escolher as
pastas. O Storgo deve repetir as tentativas automaticamente e mostrar onde
a versão atual chegou, sem exigir que a pessoa configure endereços IP ou
quantidades de réplicas.

| O que a pessoa vê | O que isso significa |
| --- | --- |
| Salvo no notebook. Aguardando o desktop. | Fechar o notebook pausa a entrega até que os dois possam se conectar novamente. |
| Recebido no desktop. Aguardando gravação na pasta. | Os dados chegaram. Falta de espaço ou de permissão ainda pode impedir a gravação na pasta. |
| Versão 3 salva na pasta do desktop às 14h32. | O notebook pode ser desligado. Uma nova edição inicia outra entrega. |
| As duas versões foram preservadas. Confira o conflito. | Alguém alterou o arquivo no destino. O Storgo manteve as duas cópias. |

O primeiro protótipo mantém as edições do destino na própria máquina e não
propaga exclusões. A confirmação registra o que aconteceu naquele momento.
Mantenha backups independentes para recuperar dados em caso de exclusão,
corrupção ou perda de um dispositivo.

## Onde os dados ficam

1. **Conexão direta.** Começamos em uma rede local confiável. Os computadores
   precisam estar ligados e conectados ao mesmo tempo para transferir os
   dados. A origem conserva as pendências após reiniciar.
2. **Servidor próprio.** Um terceiro dispositivo com o mesmo serviço Storgo
   poderá guardar o arquivo e as instruções para entregá-lo depois. Quando
   ele confirmar a gravação persistente, o notebook poderá ser desligado.
   O desktop ainda precisará buscar o arquivo e confirmar a gravação na pasta.
3. **Serviço gerenciado opcional.** Para quem não tem um dispositivo sempre
   ligado, vale estudar um serviço pago de armazenamento temporário de
   transferências criptografadas. Antes de um piloto, precisamos de adesão
   explícita, criptografia antes do envio, um plano de recuperação de chaves
   e regras claras de expiração e exclusão. A escolha do provedor segue aberta.

## Como testar a soberania dos dados

- Sem internet, instalar a partir de um pacote local, conectar os dispositivos,
  copiar um arquivo e retomar uma pendência sem conta ou assinatura do
  fornecedor. Repetir com um servidor próprio.
- Permitir que a pessoa escolha quais dispositivos podem gravar em cada
  pasta e revogue o acesso. Explicar que revogar o acesso não apaga as
  cópias já entregues.
- Encerrar o Storgo e abrir os arquivos entregues em aplicativos comuns.
  Os modos direto e com servidor próprio devem continuar funcionando mesmo
  se o serviço gerenciado encerrar as atividades.

## Como testar a simplicidade

Em cada etapa, observar o que a pessoa precisa configurar, como identifica
onde o arquivo está e o que consegue fazer se a entrega parar. Em um piloto
pequeno, registrar a configuração inicial, o tempo até a primeira cópia, os
pedidos de ajuda e se a pessoa sabe quando pode fechar o notebook. Qualquer
confirmação falsa ou perda de edição exige corrigir o fluxo antes de avançar.

Antes de ampliar o escopo, conversar com várias pessoas sobre a última
transferência que fizeram. Verificar quantas vezes os dispositivos estiveram
ligados juntos e se precisavam de uma pasta sincronizada, de uma cópia
avulsa ou de um backup para restauração. Tratar pedidos individuais de
streaming de mídia, compartilhamento externo e backup como perguntas de
pesquisa até que observações recorrentes justifiquem mudar o roadmap.
