# Storgo — System Overview

> **Marco de referência:** v0.4 com o [piloto da v0.5](v0.5.md)
> **Status:** Experimental  
> **Linguagem:** Go  
> **Arquitetura:** Armazenamento distribuído de objetos endereçados por conteúdo  
> **Licença:** [MIT](../LICENSE)

## Sumário

1. [Visão geral](#1-visão-geral)
2. [Objetivos do projeto](#2-objetivos-do-projeto)
3. [Conceitos fundamentais](#3-conceitos-fundamentais)
4. [Arquitetura do sistema](#4-arquitetura-do-sistema)
5. [Estrutura do projeto](#5-estrutura-do-projeto)
6. [Componentes internos](#6-componentes-internos)
7. [Armazenamento de objetos](#7-armazenamento-de-objetos)
8. [Comunicação P2P](#8-comunicação-p2p)
9. [Fluxos de funcionamento](#9-fluxos-de-funcionamento)
10. [API HTTP](#10-api-http)
11. [CLI](#11-cli)
12. [Configuração](#12-configuração)
13. [Observabilidade](#13-observabilidade)
14. [Garantias de consistência e confiabilidade](#14-garantias-de-consistência-e-confiabilidade)
15. [Segurança](#15-segurança)
16. [Testes e qualidade](#16-testes-e-qualidade)
17. [Execução local](#17-execução-local)
18. [Roadmap](#18-roadmap)
19. [Limitações atuais](#19-limitações-atuais)
20. [Referências](#20-referências)
21. [Conclusão](#21-conclusão)

## 1. Visão geral

O **Storgo** é um sistema experimental de armazenamento distribuído de objetos,
desenvolvido em Go. Ele permite armazenar, recuperar, verificar e replicar dados
entre diferentes nós de uma rede.

Em vez de identificar um arquivo pelo nome ou caminho, o Storgo identifica cada
objeto pelo seu conteúdo. Essa abordagem é conhecida como **Content-Addressable
Storage (CAS)**. O sistema usa SHA-256 para calcular identificadores e um protocolo
próprio sobre TCP para transferir objetos entre nós.

Cada nó possui armazenamento local independente e pode atuar simultaneamente
como cliente e servidor de outros nós.

**Um upload armazena o objeto localmente.** Solicite uma transferência
manual ou selecione o objeto no publicador para [pull automático](v0.5.md).
Só o nó de destino pode confirmar o recebimento por pull.

> Use apenas em redes confiáveis. As interfaces HTTP e P2P não oferecem
> autenticação, autorização ou TLS. Para desenvolvimento local, mantenha os
> endereços padrão de loopback.

### 1.1. Principais características

- Armazenamento de objetos imutáveis identificados por SHA-256.
- Deduplicação local de objetos.
- Comunicação peer-to-peer (P2P) e replicação explícita entre nós.
- Verificação de integridade nas transferências.
- Persistência da identidade dos nós.
- API HTTP e interface de linha de comando (CLI).
- Logs estruturados em JSON e métricas compatíveis com Prometheus.
- Verificações de atividade e prontidão.
- Execução em Docker e Docker Compose.

### 1.2. O que o Storgo é hoje

O usuário controla onde seus dados são armazenados e replicados. Na v0.4, o
Storgo ainda não gerencia a distribuição por conta própria. Quem chama a API
seleciona os nós, solicita as replicações e programa novas tentativas em caso
de falha.

O [piloto da v0.5](v0.5.md) oferece pull automático opcional. A escolhe
os objetos que anuncia. B busca as cópias ausentes quando ambos estão online.

Para testar a replicação manual, siga o [exemplo com dois nós](#17-execução-local).

## 2. Objetivos do projeto

O projeto permite explorar e implementar conceitos de sistemas distribuídos
utilizando Go.

| Objetivo | Descrição |
| --- | --- |
| Armazenamento distribuído | Armazenar e distribuir dados entre diferentes máquinas. |
| Endereçamento por conteúdo | Identificar objetos pelos bytes, independentemente do nome. |
| Integridade | Verificar se os objetos transferidos correspondem ao conteúdo esperado. |
| Peer-to-peer | Permitir comunicação direta entre nós. |
| Replicação | Manter cópias de objetos em diferentes nós. |
| Tolerância a falhas | Tratar falhas de comunicação, armazenamento e interrupções. |
| Observabilidade | Tornar visíveis o estado do nó e os resultados das operações. |
| Escalabilidade | Medir custos e avaliar estratégias futuras de distribuição. |

Como referência conceitual, o projeto explora problemas também encontrados
em sistemas como IPFS, Amazon S3 e Ceph, sem oferecer funcionalidades ou
garantias equivalentes.

## 3. Conceitos fundamentais

### 3.1. Objeto

Um objeto é uma sequência imutável de bytes. Pode representar uma imagem,
um documento, um vídeo, um arquivo binário, JSON, texto ou um backup.
O Storgo não precisa interpretar o formato para armazená-lo.

### 3.2. Object ID

O identificador de um objeto é a representação hexadecimal minúscula do
SHA-256 do conteúdo. Por exemplo, para os bytes de `hello`, sem quebra de linha:

```text
Conteúdo:
hello

Object ID:
2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824
```

O identificador tem 64 caracteres. Diferentes nós podem calcular o mesmo ID
independentemente, sem consultar um catálogo central.

### 3.3. Content-Addressable Storage

```text
Sistema tradicional: /files/document.pdf → conteúdo
Storgo:              SHA256(conteúdo)    → conteúdo
```

| Operação | Resultado |
| --- | --- |
| Enviar dois arquivos de conteúdo idêntico | Mesmo Object ID. |
| Renomear um arquivo sem alterar seu conteúdo | Mesmo Object ID. |
| Alterar um byte do arquivo | Na prática, um novo Object ID. |
| Reenviar conteúdo já armazenado no nó | Reutilização do objeto existente após verificação. |

Guarde o ID retornado pelo upload. A API atual não oferece busca pelo nome
original do arquivo.

### 3.4. Nó (Node)

Um nó é uma instância independente do Storgo. Cada nó possui identidade
própria, diretório de dados, armazenamento local, servidor HTTP, listener TCP
para comunicação P2P e métricas operacionais. Pode enviar e receber objetos.

### 3.5. Peer

Um peer é outro nó com o qual o nó local se comunica. Na implementação
atual, o endereço TCP de cada destino é informado explicitamente:

```text
127.0.0.1:7000
127.0.0.1:7001
node-b:7000
```

### 3.6. Réplica

Uma réplica é uma cópia de um objeto armazenada em outro nó.

```text
Node A ─── Objeto X
Node B ─── Objeto X
Node C ─── Objeto X
```

Nesse exemplo, existem três cópias do mesmo objeto. Se um dos nós sair do ar,
o Storgo não cria automaticamente uma nova cópia para manter esse total.

## 4. Arquitetura do sistema

Os nós transferem objetos diretamente, sem depender de um servidor
coordenador central. Cada nó possui as mesmas capacidades e pode iniciar
ou receber operações de transferência.

### 4.1. Arquitetura de alto nível

```mermaid
flowchart TB
    Client[Application / CLI]

    subgraph NodeA["Node A"]
        HTTPA[HTTP API]
        CoreA[Node]
        StoreA[(Object Storage)]
        P2PA[P2P TCP]
        MetricsA[Observability]

        HTTPA --> CoreA
        CoreA --> StoreA
        CoreA <--> P2PA
        HTTPA --> MetricsA
    end

    subgraph NodeB["Node B"]
        HTTPB[HTTP API]
        CoreB[Node]
        StoreB[(Object Storage)]
        P2PB[P2P TCP]

        HTTPB --> CoreB
        CoreB --> StoreB
        CoreB <--> P2PB
    end

    subgraph NodeC["Node C"]
        HTTPC[HTTP API]
        CoreC[Node]
        StoreC[(Object Storage)]
        P2PC[P2P TCP]

        HTTPC --> CoreC
        CoreC --> StoreC
        CoreC <--> P2PC
    end

    Client -->|HTTP| HTTPA
    Client -->|HTTP| HTTPB
    Client -->|HTTP| HTTPC

    P2PA <-->|TCP| P2PB
    P2PB <-->|TCP| P2PC
    P2PA <-->|TCP| P2PC
```

As conexões P2P representam caminhos possíveis de comunicação, não sessões
permanentes estabelecidas automaticamente. Todos os nós oferecem os mesmos
recursos de observabilidade, ilustrados apenas no nó A.

### 4.2. Camadas da arquitetura

| Camada | Responsabilidade |
| --- | --- |
| Interface | Disponibilizar CLI e API HTTP. |
| Aplicação | Coordenar as operações dos nós. |
| Protocolo | Definir mensagens e transferências de objetos. |
| Transporte | Gerenciar conexões TCP e seu ciclo de vida. |
| Armazenamento | Persistir, recuperar e verificar objetos. |
| Observabilidade | Registrar logs, métricas e estado operacional. |

### 4.3. Arquitetura interna de um nó

```mermaid
flowchart TD
    CLI[CLI]
    App[External Application]
    HTTPClient[HTTP Client]
    API[HTTP API]
    Node[Node]
    Identity[Identity]
    Transfer[internal/node/peer]
    Adapter[internal/node/pull]
    Manager[internal/replication]
    Catalog[internal/catalog]
    Reconcile[Reconciliation]
    Store[Object Store]
    PeerConn[internal/peerconn]
    Protocol[pkg/p2p]
    Disk[(File System)]
    Remote[Remote Peer]
    Obs[Logs and Metrics]

    CLI --> HTTPClient
    HTTPClient --> API
    App --> API
    API --> Node
    API --> Obs
    Node --> Identity
    Node --> Store
    Node --> Transfer
    Node --> Reconcile
    Reconcile --> Transfer
    Node -->|publish| Catalog
    Catalog --> Disk
    Node -->|start| Manager
    Manager -->|List, Fetch, Has| Adapter
    Adapter -->|Has| Store
    Adapter -->|List, Fetch| Transfer
    Transfer -->|List| Catalog
    Transfer --> Store
    Transfer --> Protocol
    Transfer --> PeerConn
    PeerConn <--> Remote
    Store --> Disk
    Identity --> Disk
```

O armazenamento responde pela integridade dos dados. O protocolo define
como os objetos são transmitidos. O transporte controla as conexões de rede.
Essa separação permite mudar a gestão das conexões sem alterar as regras
de publicação de objetos em disco.

## 5. Estrutura do projeto

```text
storgo/
├── cmd/
│   ├── storgo/
│   │   └── main.go
│   └── storgod/
│       ├── main.go
│       ├── client.go
│       └── serve.go
├── config/
│   └── config.go
├── internal/
│   ├── catalog/
│   │   ├── catalogdb/
│   │   └── migrations/
│   ├── cryptoutil/
│   ├── httpapi/
│   ├── httpclient/
│   ├── legacy/
│   │   └── store/
│   ├── node/
│   │   ├── peer/
│   │   └── pull/
│   ├── peerconn/
│   ├── replication/
│   ├── server/
│   └── store/
├── pkg/
│   └── p2p/
├── docs/
│   ├── benchmarks/
│   ├── plans/
│   ├── rfcs/
│   └── tech-specs/
├── Dockerfile
├── compose.yaml
├── compose.pull.yaml
├── scripts/
├── Makefile
├── go.mod
└── README.md
```

### 5.1. Responsabilidade dos diretórios

| Diretório | Responsabilidade |
| --- | --- |
| [cmd/storgod/](../cmd/storgod/) | Ponto de entrada do serviço atual e da CLI. |
| [cmd/storgo/](../cmd/storgo/) | Implementação experimental original. |
| [internal/node/](../internal/node/) | Coordenação das operações do nó. |
| [internal/node/peer/](../internal/node/peer/) | Mensagens de objetos, validação das páginas remotas e transferências verificadas. |
| [internal/node/pull/](../internal/node/pull/) | Configuração da origem, consulta de presença local e tradução de erros. |
| [internal/replication/](../internal/replication/) | Varreduras sequenciais, agendamento e logs dos ciclos. |
| [internal/catalog/](../internal/catalog/) | Seleção explícita, migrações SQLite e consultas com sqlc. |
| [internal/legacy/store/](../internal/legacy/store/) | Armazenamento por chave do servidor legado. |
| [internal/store/](../internal/store/) | Armazenamento e integridade dos objetos. |
| [internal/httpapi/](../internal/httpapi/) | Servidor HTTP, endpoints e observabilidade. |
| [internal/httpclient/](../internal/httpclient/) | Cliente HTTP utilizado pela CLI. |
| [internal/peerconn/](../internal/peerconn/) | Gerenciamento das conexões TCP. |
| [pkg/p2p/](../pkg/p2p/) | Delimitação dos frames P2P e componentes do transporte legado. |
| [internal/server/](../internal/server/) | Servidor experimental legado. |
| [internal/cryptoutil/](../internal/cryptoutil/) | Utilitários criptográficos da implementação legada. |
| [config/](../config/) | Configuração do experimento legado. |
| [docs/](./) | Documentação técnica e planejamento. |

### 5.2. Implementação atual versus legado

O repositório possui duas gerações da aplicação.

| Característica | `storgo` | `storgod` |
| --- | --- | --- |
| Estado | Legado | Implementação atual |
| Identificação dos dados | Chave fornecida | SHA-256 do conteúdo |
| Configuração | YAML/Viper | Flags e variáveis de ambiente |
| Execução | Demonstração experimental | Serviço independente |
| API HTTP | Não | Sim |
| CLI operacional | Não | Sim |
| Observabilidade atual | Não | Sim |
| Transferências verificadas atuais | Não | Sim |

**O foco de desenvolvimento é [cmd/storgod/](../cmd/storgod/).** Para executar
o serviço atual, use `make serve`. O comando `make run` inicia o experimento
legado, cujo modelo de armazenamento e comunicação é diferente. Seus dados
não são migrados automaticamente para o modelo atual.

## 6. Componentes internos

### 6.1. Ponto de entrada

O [main.go](../cmd/storgod/main.go) interpreta comandos, configura o contexto
da aplicação, trata sinais de encerramento e propaga erros para o sistema
operacional. O mesmo binário pode funcionar como [servidor](../cmd/storgod/serve.go)
ou [cliente HTTP](../cmd/storgod/client.go).

```text
storgod serve
storgod put
storgod get
storgod replicate
storgod fetch
storgod share
storgod unshare
```

### 6.2. Node

O [Node](../internal/node/node.go) coordena as operações da aplicação e conecta
o armazenamento local às funcionalidades distribuídas.

| Operação | Responsabilidade |
| --- | --- |
| `New` | Inicializar o nó e iniciar a escuta P2P. |
| `NewWithOptions` | Iniciar a publicação, o pull automático ou ambos conforme a configuração. |
| `SetShared` | Alterar a seleção local. |
| `Put` | Armazenar um objeto localmente. |
| `Get` | Recuperar um objeto local. |
| `PeerID` | Consultar a identidade declarada por um peer. |
| `Replicate` | Enviar um objeto para outro nó. |
| `Fetch` | Buscar um objeto em outro nó. |
| `Reconcile` | Replicar um objeto para uma lista de peers. |
| `Ready` | Verificar disponibilidade local. |
| `ReplicationStats` | Consultar estatísticas de replicação. |
| `Close` | Cancelar o pull, encerrar a escuta, aguardar o pull e fechar o catálogo após as alterações pendentes. |

### 6.3. Identity

Na primeira inicialização, [identity.go](../internal/node/identity.go) gera um
identificador aleatório de 32 bytes, representado por 64 caracteres hexadecimais.
O nó salva a identidade em disco e a reutiliza após reinicializações.

```text
Node A
    ID: a78c4d...
    Address: 127.0.0.1:7000

Node B
    ID: f83b21...
    Address: 127.0.0.1:7001
```

- **Node ID:** identifica um nó, mas não autentica o peer.
- **Object ID:** identifica um conteúdo.
- **Peer Address:** informa como alcançar um nó.

### 6.4. Object Store

O [ObjectStore](../internal/store/object_store.go) calcula hashes, escreve dados
em disco, deduplica conteúdo e verifica a integridade dos objetos. Também
gerencia arquivos temporários para que leitores não encontrem objetos
incompletos. Não precisa conhecer detalhes de HTTP ou TCP.

### 6.5. Transfer

O componente de [transferência](../internal/node/peer/transfer.go) coordena o envio
e recebimento de objetos, valida cabeçalhos, aplica limites de tamanho,
processa confirmações e delega a gravação ao armazenamento local.

A interface `peer.Store` exige duas operações.

- `OpenVerified`: abre e verifica o objeto antes do envio.
- `PutVerified`: verifica os dados recebidos antes de publicá-los.

As duas operações são implementadas pelo [armazenamento local](../internal/store/object_store.go).

### 6.6. Peer Connection

O pacote [peerconn](../internal/peerconn/) gerencia o ciclo de vida das
conexões TCP. O [listener](../internal/peerconn/listener.go) aceita conexões,
limita a concorrência e aguarda o encerramento das operações recebidas.
O código de [conexões de saída](../internal/peerconn/outbound.go) estabelece
conexões, aplica prazos e fecha os sockets em caso de cancelamento.

### 6.7. Reconciliation

A [reconciliação](../internal/node/reconcile.go) permite solicitar que um
objeto local seja enviado para uma lista de peers.

```text
Objeto X
    ├── Node B → Sucesso
    ├── Node C → Falha
    └── Node D → Sucesso
```

O nó processa os peers sequencialmente, na ordem informada, e tenta cada
endereço distinto uma única vez. Acumula os erros sem impedir as tentativas
seguintes. O cancelamento interrompe novas tentativas.

A operação não compara catálogos nem mantém um processo contínuo em segundo
plano. Cada chamada solicita novos envios do objeto indicado.

O [pull opcional](v0.5.md) funciona de forma independente. O
[gerenciador](../internal/replication/manager.go) inicia uma varredura
imediatamente e aguarda 30 segundos após cada ciclo. O [adaptador](../internal/node/pull/adapter.go)
consulta a presença local e chama o protocolo, que verifica a identidade
esperada a cada página e download. O nó fornece ao protocolo apenas
a interface de leitura `CatalogReader`. Ele controla as alterações de
seleção e contabiliza somente os envios nos contadores de replicação.

## 7. Armazenamento de objetos

### 7.1. Estrutura em disco

Cada nó possui seu próprio diretório de armazenamento. Os IDs abaixo estão
abreviados para facilitar a leitura.

```text
storgo-data/
├── node-id
├── catalog.db  (criado ao iniciar o publicador)
└── storage/
    └── objects/
        ├── 2c/
        │   └── 2cf24dba...
        ├── a7/
        │   └── a78c4d12...
        └── f8/
            └── f83b21cd...
```

Os primeiros dois caracteres do identificador distribuem os objetos em
subdiretórios, evitando concentrar todos os arquivos em um único diretório.

```text
storage/objects/{id[:2]}/{id}
```

Guarde todo o diretório de dados ao [fazer backup](v0.5.md#backup-and-restore).
O catálogo SQLite registra seleção e disponibilidade. Os bytes ficam em
`storage/`. Desativar a publicação mantém o catálogo em disco.

### 7.2. Processo de escrita

O sistema não escreve diretamente no caminho definitivo do objeto.

```mermaid
flowchart TD
    A[Receber conteúdo] --> B[Criar arquivo temporário]
    B --> C[Escrever bytes e calcular SHA-256]
    C --> D{Transferência verificada?}
    D -->|Sim| E{Hash e tamanho válidos?}
    D -->|Não| F[Sincronizar arquivo]
    E -->|Sim| F
    E -->|Não| G[Descartar temporário e retornar erro]
    F --> H[Tentar publicar usando hard link]
    H --> I{Objeto já existe?}
    I -->|Sim| J[Verificar objeto existente]
    I -->|Não| K[Sincronizar diretórios]
    J -->|Válido| K
    J -->|Inválido| L[Retornar erro de integridade]
    K --> M[Remover temporário]
    M --> N[Concluir publicação]
```

A escrita usa streaming: calcula o hash enquanto grava os bytes, sem precisar
carregar o objeto inteiro em memória.

### 7.3. Publicação atômica

A publicação cria um *hard link* para o arquivo temporário já completo.
Assim, um leitor não encontra um objeto parcialmente escrito no caminho
definitivo. O sistema também sincroniza o arquivo e os diretórios envolvidos.

Essas garantias dependem do suporte do sistema operacional e do sistema de
arquivos a hard links e à sincronização de diretórios. Uma interrupção abrupta
pode deixar arquivos temporários. A limpeza deve ocorrer sem escritas
concorrentes de nenhum processo no mesmo diretório.

### 7.4. Deduplicação

Quando um conteúdo já existe no nó, o sistema verifica o objeto armazenado
em vez de substituí-lo.

```text
Upload A ─┐
          ├── SHA256: abc123... ── Uma cópia publicada
Upload B ─┘
```

Se o objeto existente estiver corrompido, a operação retorna um erro de
integridade. O sistema não sobrescreve automaticamente essa cópia.

### 7.5. Operações de armazenamento

| Operação | Comportamento |
| --- | --- |
| `Put` | Armazena conteúdo e calcula seu identificador. |
| `Get` | Abre o objeto para leitura sem recalcular seu hash. |
| `Verify` | Recalcula o hash e verifica a integridade. |
| `OpenVerified` | Verifica o objeto, reposiciona o mesmo arquivo no início e retorna o leitor e o tamanho. |
| `PutVerified` | Lê o tamanho declarado e valida o hash esperado antes da publicação. |
| `Cleanup` | Remove arquivos temporários abandonados, sem escritas concorrentes. |

**A leitura comum não recalcula o SHA-256.** As transferências P2P utilizam
as operações verificadas.

## 8. Comunicação P2P

O Storgo utiliza um protocolo próprio sobre TCP. Cada conexão transporta
uma requisição e sua respectiva resposta.

### 8.1. Estrutura do protocolo

Os frames de controle são definidos em [frame.go](../pkg/p2p/frame.go).

```text
┌─────────────┬────────────────┬──────────────────────┐
│ Version     │ Payload Length │ Control Payload      │
│ 1 byte      │ 4 bytes        │ JSON                 │
└─────────────┴────────────────┴──────────────────────┘
```

| Campo | Descrição |
| --- | --- |
| Version | Versão do formato do frame. |
| Payload Length | Tamanho da mensagem de controle em big-endian. |
| Control Payload | Mensagem de controle em JSON. |

Quando há transferência de objetos, os bytes do conteúdo são transmitidos
imediatamente após o frame de controle. O tamanho do objeto vem no JSON,
não no campo de tamanho do frame.

```text
[Frame Header][JSON Control Message][Object Bytes]
```

### 8.2. Tipos de mensagens

As mensagens são definidas em [protocol.go](../internal/node/peer/protocol.go)
e processadas em [transfer.go](../internal/node/peer/transfer.go).

| Mensagem | Finalidade |
| --- | --- |
| `hello` | Consultar a identidade declarada por um peer. |
| `put` | Solicitar armazenamento de um objeto. |
| `get` | Solicitar recuperação de um objeto. |
| `catalog` / `catalog_page` | Solicitar ou devolver [até 256 IDs selecionados por página](../internal/node/peer/catalog.go). |
| `object` | Informar o envio dos bytes de um objeto. |
| `ok` | Confirmar uma operação. |
| `error` | Informar uma falha. |

Exemplo ilustrativo de mensagem:

```json
{
  "type": "put",
  "node_id": "<node-id>",
  "id": "<object-id>",
  "size": 1024
}
```

### 8.3. Limites operacionais

| Configuração | Limite atual |
| --- | ---: |
| Versão do frame | 1 |
| Conteúdo do frame de controle | 1 MiB |
| Objeto transferido via P2P | 64 MiB |
| Upload HTTP | 64 MiB |
| Conexões P2P simultâneas de entrada por nó | 32 |
| Endereços por reconciliação HTTP | 1 a 32 |
| Prazo de conexão recebida, contado da aceitação | 30 segundos |
| Prazo para estabelecer a conexão de transferência | 30 segundos |
| Prazo de I/O da transferência de saída após a conexão | 30 segundos |
| Timeout padrão do cliente HTTP | 2 minutos |
| Encerramento gracioso do servidor HTTP | 5 segundos |

Prazos menores definidos pelo contexto da operação prevalecem. A consulta
`hello` compartilha um único prazo de 30 segundos entre conexão e troca de
mensagens. Os prazos de rede não interrompem operações locais de disco.

Quando todas as vagas de entrada estão ocupadas, o nó fecha imediatamente
as novas conexões, antes de ler o cabeçalho.

## 9. Fluxos de funcionamento

### 9.1. Upload — Put

O upload armazena um objeto no nó que recebeu a requisição.

```mermaid
sequenceDiagram
    actor Client
    participant API as HTTP API
    participant Node
    participant Store as Object Store
    participant Disk as File System

    Client->>API: POST /objects
    API->>Node: Put(content)
    Node->>Store: Put(reader)
    Store->>Disk: Criar arquivo temporário
    Store->>Store: Calcular SHA-256
    Store->>Disk: Sincronizar e publicar
    Disk-->>Store: Sucesso
    Store-->>Node: Object ID
    Node-->>API: Object ID
    API-->>Client: 201 Created
```

**Resultado:** o objeto passa a existir localmente. Nenhuma replicação
acontece automaticamente.

Para [replicação automática](v0.5.md#from-upload-to-receipt), selecione o ID
com `storgod share ID` ou um `PUT /catalog/{id}` sem corpo em A. B consulta
uma origem e ignora os IDs que já possui.

### 9.2. Download — Get

```mermaid
sequenceDiagram
    actor Client
    participant API as HTTP API
    participant Node
    participant Store as Object Store

    Client->>API: GET /objects/{id}
    API->>Node: Get(id)
    Node->>Store: Get(id)
    Store-->>Node: Reader
    Node-->>API: Reader
    API-->>Client: Object bytes
```

Se o objeto não existe localmente, a API retorna `404 Not Found`.
O sistema não consulta automaticamente outros peers.

### 9.3. Replicação — Push

A replicação envia um objeto existente para outro nó.

```mermaid
sequenceDiagram
    actor Client
    participant A as Node A
    participant SA as Storage A
    participant B as Node B
    participant SB as Storage B

    Client->>A: Replicate(id, Node B)
    A->>SA: OpenVerified(id)
    SA-->>A: Reader + Size
    A->>B: put header
    A->>B: Object bytes
    B->>SB: PutVerified(id, size, data)
    SB->>SB: Validar tamanho e SHA-256
    SB->>SB: Publicar objeto
    SB-->>B: Sucesso
    B-->>A: ok + Object ID
    A-->>Client: 200 OK
```

O nó de origem só considera a operação bem-sucedida após receber uma
confirmação com o identificador esperado.

### 9.4. Recuperação remota — Fetch

O Fetch busca um objeto disponível em outro nó e o armazena localmente.
Ao contrário de um download, ele não devolve os bytes ao cliente HTTP.

```mermaid
sequenceDiagram
    actor Client
    participant A as Node A
    participant B as Node B
    participant SB as Storage B
    participant SA as Storage A

    Client->>A: Fetch(id, Node B)
    A->>B: get object
    B->>SB: OpenVerified(id)
    SB-->>B: Reader + Size
    B-->>A: object header
    B-->>A: Object bytes
    A->>SA: PutVerified(id, size, data)
    SA->>SA: Validar e publicar
    SA-->>A: Sucesso
    A-->>Client: 200 OK
```

### 9.5. Reconciliação

A reconciliação permite solicitar a replicação para múltiplos destinos.

```mermaid
sequenceDiagram
    actor Client
    participant A as Node A
    participant B as Node B
    participant C as Node C
    participant D as Node D

    Client->>A: Reconcile(id, B, C, D)
    A->>B: Replicate
    B-->>A: OK
    A->>C: Replicate
    C--xA: Connection failure
    A->>D: Replicate
    D-->>A: OK
    A-->>Client: 502 Bad Gateway
```

Mesmo com a resposta `502`, os nós B e D podem ter cópias válidas.
Não existe rollback distribuído das replicações concluídas. É seguro
repetir a operação para o mesmo ID se as cópias existentes forem válidas.

## 10. API HTTP

As rotas são implementadas em [handler.go](../internal/httpapi/handler.go)
e [observability.go](../internal/httpapi/observability.go).

O [handler de seleção](../internal/httpapi/catalog.go) retorna 404 quando
a publicação está desativada. As métricas usam o mesmo mapa de rotas da API.

### 10.1. Endpoints disponíveis

| Método | Endpoint | Descrição |
| --- | --- | --- |
| `GET` | `/health` | Verificar se o processo está ativo. |
| `GET` | `/ready` | Verificar disponibilidade local do nó. |
| `GET` | `/metrics` | Consultar métricas Prometheus. |
| `POST` | `/objects` | Armazenar os bytes do corpo da requisição. |
| `GET` | `/objects/{id}` | Recuperar os bytes de um objeto local. |
| `PUT` | `/catalog/{id}` | Anunciar um objeto existente. |
| `DELETE` | `/catalog/{id}` | Remover a seleção e manter os bytes armazenados. |
| `POST` | `/replicate/{id}?peer=host:port` | Replicar para um peer. |
| `POST` | `/fetch/{id}?peer=host:port` | Buscar um objeto em um peer. |
| `POST` | `/reconcile/{id}` | Replicar para os peers do corpo JSON. |

### 10.2. Upload de objeto

```bash
curl -X POST \
  --data-binary @document.pdf \
  http://127.0.0.1:8080/objects
```

Resposta — `201 Created`:

```json
{
  "id": "<sha256>"
}
```

Nos exemplos seguintes, defina `ID` com os 64 caracteres do valor retornado.

### 10.3. Download de objeto

```bash
curl -f "http://127.0.0.1:8080/objects/$ID" \
  -o copy.pdf
```

### 10.4. Replicação

```bash
curl -X POST \
  "http://127.0.0.1:8080/replicate/$ID?peer=127.0.0.1:7001"
```

### 10.5. Recuperação remota

```bash
curl -X POST \
  "http://127.0.0.1:8080/fetch/$ID?peer=127.0.0.1:7001"
```

### 10.6. Reconciliação

```bash
curl -X POST \
  -H "Content-Type: application/json" \
  -d '{
    "peers": [
      "127.0.0.1:7001",
      "127.0.0.1:7002"
    ]
  }' \
  "http://127.0.0.1:8080/reconcile/$ID"
```

### 10.7. Códigos de resposta

| Status | Significado |
| --- | --- |
| `200 OK` | Operação concluída. |
| `201 Created` | Objeto armazenado localmente. |
| `400 Bad Request` | Por exemplo, ID de leitura inválido, peer ausente ou lista de peers inválida. |
| `404 Not Found` | Objeto local ou rota não encontrada. |
| `405 Method Not Allowed` | Método não suportado em uma rota com ID. |
| `409 Conflict` | A verificação de integridade falhou ao selecionar o objeto. |
| `413 Payload Too Large` | Upload ou objeto selecionado excede 64 MiB. |
| `500 Internal Server Error` | Falha interna de leitura ou armazenamento. |
| `502 Bad Gateway` | Falha em operação envolvendo peers, inclusive falha parcial. |
| `503 Service Unavailable` | Falha de prontidão ou catálogo indisponível. |

As respostas de erro da API seguem o formato:

```json
{
  "error": "object not found"
}
```

## 11. CLI

A CLI funciona como um cliente da API HTTP. Ela não acessa diretamente
o armazenamento do nó.

```text
CLI → HTTP Client → HTTP API → Node → Object Store
```

O [Makefile](../Makefile) disponibiliza comandos simplificados.

| Comando | Descrição |
| --- | --- |
| `make serve` | Inicializar um nó. |
| `make up-replication` | Ativar A como publicador e B como consumidor no Compose. |
| `make put` | Realizar upload. |
| `make get` | Recuperar um objeto. |
| `make replicate` | Replicar um objeto. |
| `make fetch` | Buscar um objeto remoto. |
| `make reconcile` | Replicar para múltiplos peers. |
| `make health` | Consultar atividade do processo. |
| `make ready` | Consultar prontidão local. |
| `make metrics` | Consultar métricas. |
| `make help` | Listar comandos disponíveis. |

Os alvos de reconciliação, health, readiness e métricas utilizam `curl`.
As operações `put`, `get`, `replicate`, `fetch`, `share` e `unshare` utilizam o
[cliente implementado em Go](../internal/httpclient/client.go). Na chamada
direta do binário, as flags vêm antes do arquivo ou ID. `get` escreve os
bytes na saída padrão.

## 12. Configuração

A aplicação atual aceita flags e variáveis de ambiente.

### 12.1. Variáveis de ambiente

| Variável | Flag | Valor padrão | Descrição |
| --- | --- | --- | --- |
| `STORGO_DATA_DIR` | `-data` | `./storgo-data` | Diretório de persistência. |
| `STORGO_HTTP_ADDR` | `-http` | `127.0.0.1:8080` | Endereço HTTP. |
| `STORGO_P2P_ADDR` | `-p2p` | `127.0.0.1:7000` | Endereço TCP P2P. |
| `STORGO_PUBLISH_CATALOG` | `-publish-catalog` | `false` | Habilitar publicação e seleção no catálogo. |
| `STORGO_PULL_FROM` | `-pull-from` | Vazio | Host e porta P2P da origem. |
| `STORGO_PULL_ID` | `-pull-id` | Vazio | ID esperado do nó de origem. |
| `STORGO_API_URL` | `-api` | `http://127.0.0.1:8080` | URL utilizada pelo cliente. |

Configure os dois parâmetros de pull juntos. Use o ID de outro nó, com
64 caracteres hexadecimais minúsculos. Publicação e pull são independentes.
Mantenha as configurações ao reiniciar.

### 12.2. Prioridade de configuração

```text
Flags da linha de comando
        ↓
Variáveis de ambiente
        ↓
Valores padrão
```

Cada nó em execução deve possuir seu próprio diretório de dados e endereços
de escuta disponíveis. Ao usar Make, `DATA`, `HTTP`, `P2P` e `API` permitem
substituir as configurações correspondentes.

O [config.yaml](../config.yaml) pertence à implementação legada e não
configura o serviço atual.

## 13. Observabilidade

A observabilidade foi consolidada durante a v0.4. A implementação está
principalmente em [observability.go](../internal/httpapi/observability.go).

### 13.1. Logs estruturados

O servidor utiliza `log/slog` e emite um registro JSON por requisição HTTP
na saída de erro padrão. Exemplo ilustrativo:

```json
{
  "level": "INFO",
  "msg": "http request",
  "method": "POST",
  "route": "/objects",
  "status": 201,
  "duration_ms": 15
}
```

Os logs de requisições HTTP não registram IDs ou conteúdo dos objetos,
endereços dos peers nem parâmetros de consulta.

### 13.2. Health check

```http
GET /health
```

```json
{
  "status": "ok",
  "node_id": "<node-id>"
}
```

Indica que o processo está respondendo.

### 13.3. Readiness check

```http
GET /ready
```

```json
{
  "status": "ready"
}
```

Verifica se o nó permanece aberto, se o listener P2P continua aceitando
conexões e se o diretório de dados está disponível. Não verifica a
disponibilidade dos peers nem garante o sucesso de uma futura escrita.

### 13.4. Métricas Prometheus

O endpoint `GET /metrics` expõe duas famílias de contadores.

#### Requisições HTTP

```prometheus
storgo_http_requests_total{method="POST",route="/objects",status="2xx"} 150
```

Contabiliza requisições HTTP por método, rota e classe de resposta.

#### Tentativas de replicação

```prometheus
storgo_replication_attempts_total{outcome="success"} 100
storgo_replication_attempts_total{outcome="failure"} 5
```

Contabiliza tentativas de envio de réplicas concluídas pelo nó de origem.
Não inclui operações de `fetch` nem recebimentos de objetos.

Uma única requisição HTTP de reconciliação pode gerar várias tentativas de
replicação. Por exemplo, um `502` pode corresponder a uma tentativa com
sucesso e outra com falha. Os contadores ficam em memória e voltam a zero
quando o processo reinicia.

### 13.5. Pull automático

Consulte [`pull_cycle` em B](v0.5.md#reading-a-pull-cycle). `received` conta
novas cópias, `present` conta objetos já presentes e `first_error` ajuda a
diagnosticar falhas. Mesmo com prontidão local, a origem pode estar
indisponível. Os contadores de envio excluem os pulls.

## 14. Garantias de consistência e confiabilidade

O modelo atual prioriza integridade e publicação local de objetos completos.
Não existe consenso distribuído nem transações entre nós.

| Garantia | Estado |
| --- | --- |
| Imutabilidade pela API de objetos | Implementada |
| Identificação por conteúdo | Implementada |
| Deduplicação local | Implementada |
| Publicação atômica local | Implementada em sistemas de arquivos compatíveis |
| Verificação antes do envio P2P | Implementada |
| Verificação antes da publicação recebida | Implementada |
| Persistência após reinicialização | Implementada e coberta por testes |
| Confirmação de replicação | O push recebe confirmação. No pull, só B confirma o recebimento. |
| Repetição segura de replicação válida | Implementada |
| Tratamento de falhas parciais | Implementado |
| Replicação automática | Piloto opcional da v0.5 para objetos selecionados de uma origem. |
| Consenso distribuído | Não implementado |
| Reparação automática de réplicas | Não implementada |
| Consistência global entre nós | Não garantida |

### 14.1. Comportamento em falhas

| Cenário | Comportamento esperado |
| --- | --- |
| Transferência interrompida | O objeto incompleto não é publicado. |
| Hash recebido incorreto | A publicação é rejeitada. |
| Objeto duplicado | Uma gravação repetida verifica a cópia. O pull verifica apenas a presença. |
| Peer indisponível | A chamada manual retorna erro. O pull tenta outra vez em um ciclo posterior. |
| Confirmação perdida | O destino pode possuir uma cópia válida. |
| Falha parcial na reconciliação | As cópias concluídas são preservadas. |
| Reinicialização do processo | Identidade e objetos publicados são reutilizados. |
| Objeto existente corrompido | A verificação retorna erro, sem substituição automática. |

Uma falha tardia de sincronização ou limpeza pode ocorrer depois da publicação
do objeto completo. Por isso, uma resposta de erro não significa necessariamente
que o objeto esteja ausente.

O [teste de reinicialização abrupta](../internal/node/restart_test.go) encerra
o processo do receptor após uma confirmação. Ele verifica os bytes, o hash e
a identidade ao reabrir o diretório. Esse cenário não simula queda de energia
nem falha do hardware.

## 15. Segurança

> **Execute o Storgo exclusivamente em redes confiáveis na versão atual.**

O SHA-256 identifica o conteúdo e permite verificar sua integridade. Ele não
fornece confidencialidade nem autenticação. Um cliente HTTP pode indicar o
endereço ao qual o nó tentará se conectar.

**O catálogo controla quais IDs são anunciados.** Quem acessa a API HTTP
de A pode alterar a seleção quando a publicação está ativa. Peers que sabem
o ID podem buscar o objeto mesmo após `unshare`.

### 15.1. Estado atual

| Recurso | Estado |
| --- | --- |
| Verificação de integridade por SHA-256 | Implementada |
| Validação de Object IDs | Implementada |
| Limitação de tamanho de uploads e transferências | Implementada |
| Limitação de conexões P2P recebidas | Implementada |
| Timeouts e deadlines | Implementados |
| Autenticação HTTP | Não implementada |
| Autenticação de peers | Não implementada |
| Autorização | Não implementada |
| TLS no servidor | Não implementado |
| Criptografia em repouso no serviço atual | Não implementada |
| Restrição de destinos P2P fornecidos pelo cliente | Não implementada |

O [roadmap](./ROADMAP.md#security-before-untrusted-deployment) descreve o
trabalho necessário antes de expor o serviço a clientes não confiáveis.

## 16. Testes e qualidade

O projeto possui testes para armazenamento, comunicação, HTTP e ciclo de
vida dos nós.

### 16.1. Principais cenários

- [Escritas concorrentes, deduplicação e integridade](../internal/store/object_store_test.go).
- [Publicação verificada](../internal/store/verified_test.go) e [falhas de escrita em disco](../internal/store/write_failure_test.go).
- [Encerramento durante a recepção](../internal/node/node_test.go) e [cancelamento de chamadas](../internal/node/hello_test.go).
- [Objetos vazios, limite de 64 MiB e perda de confirmação](../internal/node/transfer_test.go).
- [Peer indisponível e falhas parciais de reconciliação](../internal/node/reconcile_test.go).
- [Reinicialização abrupta](../internal/node/restart_test.go).
- [Compatibilidade entre versões](../cmd/storgod/compatibility_test.go).
- [Métricas de requisições e replicações](../internal/httpapi/observability_test.go).
- [Pull após indisponibilidade](../internal/node/pull_test.go) e [paginação e interrupções](../internal/node/pull_integration_test.go).

### 16.2. Comandos de validação

| Comando | Finalidade |
| --- | --- |
| `make docker-e2e-replication` | Testar recuperação automática em contêineres isolados. |
| `make test` | Executar testes automatizados. |
| `make race` | Detectar condições de corrida. |
| `make vet` | Executar análises estáticas. |
| `make coverage` | Gerar relatório de cobertura. |
| `make check` | Executar vet, testes, race detector e build. |

A matriz de compatibilidade entre versões requer caminhos explícitos para
dois binários, conforme o [relatório de validação](./benchmarks/0001-verified-object-transfers.md).

### 16.3. Benchmarks

```bash
make bench
make bench-store
make bench-node
```

O projeto mede o desempenho do armazenamento e da replicação. O
[relatório de benchmarks](./benchmarks/0001-verified-object-transfers.md)
registra medições anteriores com objetos de 1 MiB e transferências em loopback.

Exemplo dos resultados documentados para a revisão candidata em macOS:

| Operação | Taxa de transferência mediana |
| --- | ---: |
| Escrita de objeto novo | 88,66 MB/s |
| Escrita de objeto duplicado | 127,48 MB/s |
| Primeira publicação por replicação | 75,66 MB/s |
| Reconciliação repetida | 115,69 MB/s |

Esses números representam ambientes e revisões específicos, não garantias
de desempenho em produção.

### 16.4. Integração contínua

O projeto utiliza [GitHub Actions](../.github/workflows/go-build-test.yml).
A pipeline executa o download de dependências, os testes automatizados,
o detector de corridas e o build em Linux e macOS.

## 17. Execução local

### 17.1. Pré-requisitos

- Go;
- GNU Make;
- curl;
- Docker e Docker Compose, opcionalmente.

Execute os comandos na raiz do repositório. O exemplo pressupõe as
configurações padrão e usa três terminais.

### 17.2. Inicializar o primeiro nó

No primeiro terminal:

```bash
make serve
```

```text
Node A
HTTP: 127.0.0.1:8080
P2P:  127.0.0.1:7000
Data: ./storgo-data
```

### 17.3. Inicializar o segundo nó

No segundo terminal:

```bash
make serve \
  DATA=./storgo-data-b \
  HTTP=127.0.0.1:8081 \
  P2P=127.0.0.1:7001
```

```text
Node B
HTTP: 127.0.0.1:8081
P2P:  127.0.0.1:7001
Data: ./storgo-data-b
```

### 17.4. Verificar disponibilidade

No terceiro terminal, verifique os dois nós:

```bash
make health
make ready
make ready API=http://127.0.0.1:8081
```

### 17.5. Armazenar um objeto

```bash
make put FILE=README.md
```

Substitua o valor abaixo pelo `id` retornado no JSON, sem os sinais `<` e `>`.

```bash
ID="<object-id>"
```

### 17.6. Replicar para o segundo nó

```bash
make replicate \
  ID="$ID" \
  PEER=127.0.0.1:7001
```

O cliente envia a solicitação HTTP ao nó A. É o nó A que abre a conexão
TCP com a porta P2P do nó B.

### 17.7. Recuperar o objeto no segundo nó

```bash
make get \
  API=http://127.0.0.1:8081 \
  ID="$ID" > copy.txt
```

### 17.8. Validar o resultado

```bash
cmp README.md copy.txt
```

Se os arquivos forem idênticos, `cmp` não produzirá saída e retornará
sucesso. Encerre cada servidor com `Ctrl+C`. Os dados permanecem nos
respectivos diretórios.

### 17.9. Docker Compose

A configuração em [compose.yaml](../compose.yaml) inicializa dois nós com
volumes independentes. Antes de usá-la, libere as portas 8080 e 8081
encerrando os servidores locais do exemplo anterior.

```bash
make up
```

```mermaid
flowchart LR
    Client[Host Machine]

    subgraph Docker[Docker Compose Network]
        A[Node A]
        B[Node B]
        VA[(Volume A)]
        VB[(Volume B)]
        A --> VA
        B --> VB
        A <-->|TCP 7000| B
    end

    Client -->|HTTP 8080| A
    Client -->|HTTP 8081| B
```

| Serviço | HTTP no host | P2P interno |
| --- | --- | --- |
| Node A | `127.0.0.1:8080` | `node-a:7000` |
| Node B | `127.0.0.1:8081` | `node-b:7000` |

Os volumes do Compose são independentes dos diretórios usados na execução
local. Faça o upload no nó A do Compose e use o ID retornado:

```bash
make put FILE=README.md
ID="<object-id>"
make replicate ID="$ID" PEER=node-b:7000
```

O nome `node-b` é resolvido pelo nó A dentro da rede do Compose. Para
consultar os contêineres, acompanhar os logs e encerrar o ambiente:

```bash
make ps
make logs
# Use Ctrl+C para sair do acompanhamento dos logs.
make down
```

O encerramento padrão preserva os volumes e os dados armazenados.

Para o [fluxo automático](docker.md#automatic-replication-with-rest-client),
execute `make up-replication` e abra [replication.http](replication.http).
Os dois modos do Compose usam os mesmos volumes. `make up` volta ao modo manual.

## 18. Roadmap

O [roadmap](./ROADMAP.md) organiza o desenvolvimento em marcos de engenharia.
Eles não representam necessariamente versões publicadas.

| Versão | Marco | Status |
| --- | --- | --- |
| v0.1 | Local Storage | Implementado |
| v0.2 | Distributed Storage | Implementado |
| v0.3 | Developer Experience | Implementado |
| v0.4 | Reliability and Observability | Implementado |
| RFC 0002 | Reusable Peer Messaging | Selecionado para protótipo |
| v0.5 | [Automatic Replication](v0.5.md) | Em verificação |
| v0.6 | One-way Folder Sync | Proposto |

### 18.1. v0.1 — Local Storage

- Armazenamento por conteúdo e identificação por SHA-256.
- Imutabilidade, deduplicação e verificação de integridade.
- Publicação atômica local.

### 18.2. v0.2 — Distributed Storage

- Identidade persistente.
- Comunicação TCP e protocolo P2P.
- Replicação, recuperação remota e transferências verificadas.

### 18.3. v0.3 — Developer Experience

- CLI, API HTTP e configuração.
- Docker e Docker Compose.
- Automação com Makefile.

### 18.4. v0.4 — Reliability and Observability

- Logs estruturados e métricas Prometheus.
- Verificações de atividade e prontidão.
- Reconciliação explícita e tratamento de falhas.
- Benchmarks e testes de recuperação.

### 18.5. RFC 0002 — Peer Messaging

O próximo experimento técnico propõe transformar parte da infraestrutura P2P
em uma biblioteca reutilizável por outras aplicações Go.

O objetivo é permitir que dois programas troquem mensagens diretamente
sem depender do armazenamento de objetos, de HTTP, de uma identidade
persistida em arquivo ou de um servidor específico do Storgo.

A API pública proposta ainda não está disponível. Consulte a
[RFC 0002 — Peer Messaging](./rfcs/0002-peer-messaging.md).

### 18.6. v0.5 — Automatic Replication

[RFC 0003 — Pull-based object replication](rfcs/0003-pull-based-object-replication.md) ·
[Tech Spec 0003](tech-specs/0003-pull-based-object-replication.md) ·
[Implementation Plan 0003](plans/0003-pull-based-object-replication.md)

```mermaid
flowchart TD
    Start[Start on B] --> Page[Request catalog page from A]
    Page -->|Valid page| Check[Check local objects]
    Check --> Pull[Fetch missing objects in order]
    Pull --> More{Next cursor?}
    More -->|Yes| Page
    More -->|No| Wait[Wait 30 seconds]
    Page -->|Unavailable| Wait
    Wait --> Start
```

### 18.7. v0.6 — One-way Folder Sync

Associar cada objeto a um caminho relativo e à revisão de origem. Confirmar
o arquivo somente após gravá-lo na pasta de destino. Preservar edições em
conflito e manter exclusões locais. A [visão de produto](product/vision.pt-BR.md)
e o [roadmap](ROADMAP.md#proposed-next-milestones) detalham as próximas
etapas e explicam por que adiar a descoberta de nós e os estudos de escala.

## 19. Limitações atuais

| Área | Limitação |
| --- | --- |
| Replicação | Cada consumidor consulta uma origem. Os dois nós precisam estar online durante a transferência. |
| Descoberta | Os endereços dos peers precisam ser conhecidos. |
| Disponibilidade | Não existe troca automática para outro nó em caso de falha. |
| Recuperação | Não existe reparação automática em segundo plano. |
| Armazenamento | Objetos são armazenados integralmente no sistema de arquivos local. |
| Transferência | Limite de 64 MiB por objeto no upload HTTP e nas transferências P2P. |
| Distribuição | Não existe algoritmo automático de posicionamento. |
| Segurança | Ausência de autenticação, autorização e TLS. |
| Metadados | Não existe catálogo distribuído de objetos. |
| Exclusão | DELETE remove apenas a seleção. A API mantém os objetos armazenados. |
| Versionamento | Não existe gerenciamento de versões por nome lógico. |
| Consistência | Não existe consenso distribuído. |

## 20. Referências

### Documentação funcional

| Documento | Conteúdo |
| --- | --- |
| [README.md](../README.md) | Apresentação do projeto. |
| [Documentação principal](./README.md) | Índice da documentação. |
| [v0.1 — Local Storage](./v0.1.md) | Armazenamento e integridade. |
| [v0.2 — Storage Nodes](./v0.2.md) | Comunicação e transferências. |
| [v0.3 — Developer Experience](./v0.3.md) | API HTTP, CLI e configuração. |
| [v0.4 — Observability](./v0.4-observability.md) | Métricas e reconciliação. |
| [v0.5 — Automatic Replication](./v0.5.md) | Seleção no catálogo e recuperação. |
| [Commands](./commands.md) | Comandos de desenvolvimento. |

### Arquitetura e planejamento

| Documento | Conteúdo |
| --- | --- |
| [Roadmap](./ROADMAP.md) | Evolução e marcos de engenharia. |
| [RFC 0001](./rfcs/0001-go-interfaces-and-object-transfers.md) | Interfaces e responsabilidade das transferências. |
| [RFC 0002](./rfcs/0002-peer-messaging.md) | Biblioteca reutilizável de mensagens P2P. |
| [Tech Spec 0001](./tech-specs/0001-verified-object-transfers.md) | Transferências verificadas. |
| [Tech Spec 0002](./tech-specs/0002-peer-messaging.md) | Proposta técnica de Peer Messaging. |
| [RFC 0003](rfcs/0003-pull-based-object-replication.md) · [Tech Spec](tech-specs/0003-pull-based-object-replication.md) | Pull automático e catálogo. |
| [Benchmarks](./benchmarks/0001-verified-object-transfers.md) | Resultados de desempenho e validação. |

## 21. Conclusão

O Storgo possui quatro pilares arquiteturais:

```mermaid
flowchart TB
    Storgo[Storgo]
    Storgo --> Storage[Content-Addressable Storage]
    Storgo --> Network[Peer-to-Peer Networking]
    Storgo --> Integrity[Data Integrity]
    Storgo --> Reliability[Reliability and Observability]
    Storage --> Immutable[Immutable Objects]
    Storage --> Dedup[Deduplication]
    Network --> Push[Replication]
    Network --> Pull[Fetch]
    Network --> Auto[Optional catalog pull]
    Integrity --> SHA[SHA-256]
    Integrity --> Verified[Verified Transfers]
    Reliability --> Metrics[Metrics]
    Reliability --> Recovery[Failure Handling]
```

O Storgo armazena objetos imutáveis. É possível solicitar transferências
individuais ou deixar B buscar automaticamente os objetos selecionados
que faltam. A [próxima etapa proposta](ROADMAP.md#v06--one-way-folder-sync)
inclui caminhos de arquivos, controle de revisões e confirmação após a
gravação na pasta de destino.
