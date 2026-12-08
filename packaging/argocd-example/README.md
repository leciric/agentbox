# agentbox-pool no ict-us-dev via Argo CD (exemplo GitOps)

Este diretório é um **exemplo** do que vai no repositório GitOps da organização,
no mesmo formato do `stefanini-applications/igor-test-argocd`. Ele não roda daqui:
o GitHub só lê `.github/` na raiz de um repositório. Copie o conteúdo de
`packaging/argocd-example/` para a raiz do repositório GitOps.

O ict-us-dev é o **Kubernetes on-prem do RODC**, não um AKS. Por isso não há nada de
Azure presumido: sem Envoy Gateway/HTTPRoute, sem `managed-csi`, sem Entra. O que
depende de como o RODC opera o cluster está como placeholder marcado
`PENDENTE: doc RODC` em `values.yaml` e listado em [Pendências](#pendências-doc-rodc).

```
apps/agentbox-pool/ict-us-dev/
  Chart.yaml     chart guarda-chuva: depende de agentbox-pool (OCI)
  values.yaml    valores do ict-us-dev, sob a chave agentbox-pool:
argocd.yaml      namespace (agentbox) e ambientes
.github/workflows/
  validate.yml             helm dependency build + lint + template de cada ambiente
  resources.yml            comenta no PR os objetos, imagens, node pools e requests
  release.yml              no main, cria a tag <app>-<env>-<versão> do que mudou
  generate_sync_table.yml  gera SYNC.md (app, ambiente, dependência, versão)
  apim.yml                 não se aplica: veja abaixo
  mirror.yml               (extra) copia chart e imagens do GHCR para o ACR
```

## De onde vem o chart

No padrão, os apps dependem de `standard-service` 1.7.11 em
`oci://acrinnovationcloud.azurecr.io/charts`. Aqui a dependência é o
`agentbox-pool`, publicado pelo workflow `Pool images`
(`.github/workflows/pool-images.yml` do leciric/agentbox) em:

| O quê | GHCR (origem, público) | ACR (espelho proposto) |
|---|---|---|
| chart | `oci://ghcr.io/leciric/charts/agentbox-pool` | `oci://acrinnovationcloud.azurecr.io/charts/agentbox-pool` |
| hub | `ghcr.io/leciric/agentbox-hub:<versão>` | `acrinnovationcloud.azurecr.io/agentbox/agentbox-hub:<versão>` |
| runner | `ghcr.io/leciric/agentbox-runner:<versão>` | `acrinnovationcloud.azurecr.io/agentbox/agentbox-runner:<versão>` |

A versão do chart é a do release ou nightly do AgentBox, sem o `v`, e as tags das
imagens são essa mesma versão por padrão. Hoje só existem nightlies do pool (o
0.18.0 é anterior ao chart): o exemplo fixa `0.19.0-nightly.20261208.239`. Troque
por `0.19.0` quando sair.

**Proposta: espelhar no `acrinnovationcloud`**, que é o registry do padrão, com o
`mirror.yml` (disparo manual com a versão). Ele faz `helm pull` + `helm push` do
chart e `crane copy` das duas imagens, mantendo as duas arquiteturas e os digests.
Opcionalmente copia também o `postgres:17-alpine`, caso o cluster não alcance o
Docker Hub. Se preferir não espelhar, troque o `repository` em `Chart.yaml` pela
linha comentada do GHCR, os `image.repository` em `values.yaml` por
`ghcr.io/leciric/...`, e esvazie `imagePullSecrets`.

## Verificar localmente

Com helm 3.22 e login no ACR (`helm registry login acrinnovationcloud.azurecr.io`):

```bash
cd apps/agentbox-pool/ict-us-dev
helm dependency build .
helm lint --strict . -f values.yaml
helm template agentbox-pool . -n agentbox -f values.yaml
```

Antes do espelho existir, rode contra o GHCR trocando o repositório:

```bash
sed -i 's#oci://acrinnovationcloud.azurecr.io/charts#oci://ghcr.io/leciric/charts#' Chart.yaml
helm dependency build . && helm template agentbox-pool . -n agentbox -f values.yaml
```

Assim foi verificado neste PR: renderiza Deployment (hub, 2 réplicas), StatefulSet
(Postgres), Ingress, ScaledJob + TriggerAuthentication (KEDA), NetworkPolicies e
PDB. Todas as chaves existem no `values.yaml` do chart (o `values.schema.json`
dele também valida), nenhum nodeSelector de AKS ou arm64 sobra, e as variantes
comentadas (runner `ondemand` e Postgres externo) também renderizam.

## Pré-requisitos (alguém precisa criar)

1. **Repositório GitOps** com este conteúdo na raiz, e os secrets de Actions
   `ACR_USERNAME`/`ACR_PASSWORD` (pull) e, para o `mirror.yml`,
   `ACR_PUSH_USERNAME`/`ACR_PUSH_PASSWORD` (push em `charts/` e `agentbox/`).
2. **Registro no Argo CD**: o repositório e o `argocd.yaml` registrados como os
   outros apps do padrão (ApplicationSet ou Application). O nome do ambiente em
   `argocd.yaml` precisa casar com o diretório: o padrão usa `[ict-dev, na-dev]`,
   este exemplo usa `ict-us-dev`; confirme qual nome o registro espera. Um
   Application equivalente, para referência:

   ```yaml
   apiVersion: argoproj.io/v1alpha1
   kind: Application
   metadata:
     name: agentbox-pool
     namespace: argocd
   spec:
     project: default
     source:
       repoURL: https://github.com/<org>/<repo-gitops>.git
       targetRevision: main
       path: apps/agentbox-pool/ict-us-dev
       helm:
         valueFiles: [values.yaml]
     destination:
       name: ict-us-dev
       namespace: agentbox
     syncPolicy:
       automated: {prune: true, selfHeal: true}
   ```

   O repositório OCI do chart (`acrinnovationcloud.azurecr.io/charts`, ou
   `ghcr.io/leciric/charts`) precisa estar cadastrado no Argo CD como repositório
   Helm OCI, com credencial no caso do ACR.
3. **KEDA 2.12+ no ict-us-dev**, se ainda não houver (`kubectl get crd
   scaledjobs.keda.sh`). Sem ele, o ScaledJob não é aceito. Instalação:
   `helm install keda kedacore/keda -n keda --create-namespace` (ou pelo próprio
   GitOps).
4. **Namespace `agentbox`**, com Pod Security que permita pods privilegiados (o
   Docker nos runners exige: `pod-security.kubernetes.io/enforce: privileged`).
5. **Secrets no namespace `agentbox`**, criados à mão, fora do git:

   ```bash
   # Segredo interno entre réplicas do hub (o Argo CD não usa o lookup do Helm,
   # então o chart não consegue gerar e guardar um sozinho):
   kubectl -n agentbox create secret generic agentbox-hub-internal \
     --from-literal=secret="$(openssl rand -hex 24)"

   # Pull do ACR, se o cluster ainda não tiver acesso:
   kubectl -n agentbox create secret docker-registry acr-pull \
     --docker-server=acrinnovationcloud.azurecr.io \
     --docker-username=<usuário> --docker-password=<senha>
   ```

   - **Runner secret** (`abx_q_…`, Secret `agentbox-runner`, chave `secret`): só
     existe depois que o hub sobe, porque é o hub que o gera. Veja
     [Depois do deploy](#depois-do-deploy). Até lá o ScaledJob existe mas nenhum
     runner é criado, porque não há placement na fila.
   - **Postgres externo** (se usar a alternativa comentada em `values.yaml`):
     `kubectl -n agentbox create secret generic agentbox-pool-dsn
     --from-literal=dsn='postgres://agentbox:<senha>@<host>:5432/agentbox?sslmode=require'`.
   - **Entra** (só se for ligado, o que não é o padrão aqui): app registration
     própria do hub, redirect `https://<host>/hub/auth/entra/callback`, e
     `kubectl -n agentbox create secret generic agentbox-hub-entra
     --from-literal=client-secret=<valor>`. Detalhes no README do chart, seção
     de Entra.
6. **Senha do Postgres**: com Postgres no cluster, `database.postgres.password`
   precisa ser fixa (o Argo CD não tem `lookup`; vazia, viraria uma senha nova a
   cada sync e o hub perderia o acesso ao banco). Ela entra no DSN sem escape: só
   letras, dígitos e `-`. Não commite o valor real: injete no sync (parâmetro
   `agentbox-pool.database.postgres.password` do Application, ou o plugin de
   secrets que o Argo CD do RODC usar). O chart não aceita um Secret existente
   para essa senha; se isso for um impedimento, use o **Postgres externo**, que
   aceita (`database.external.existingSecret`).
7. **DNS e certificado** do host do hub apontando para o ingress do ict-us-dev
   (veja Pendências).

## Depois do deploy

Os comandos abaixo são os do CLI (`internal/cli/pool.go`, `project.go`) e do hub
(`hub/cmd/agentbox-hub`), com os nomes de objeto que este `values.yaml` gera
(`fullnameOverride: agentbox-pool`).

1. **Dono do hub.** No primeiro start o hub imprime um link de setup de uso
   único. Quem abrir primeiro vira o dono. Se ele já tiver saído do log, gere
   outro:

   ```bash
   kubectl -n agentbox exec deploy/agentbox-pool-hub -- /agentbox-hub link
   ```

2. **Runner secret** (`abx_q_…`), mostrado uma única vez, e o Secret que os
   runners e o KEDA leem:

   ```bash
   kubectl -n agentbox exec deploy/agentbox-pool-hub -- /agentbox-hub pool runner-secret ict-us-dev
   kubectl -n agentbox create secret generic agentbox-runner --from-literal=secret=abx_q_…
   ```

   Para trocar: gere outro, atualize o Secret e revogue o antigo
   (`/agentbox-hub pool tokens`, `/agentbox-hub pool revoke <id>`).

3. **Pool token por usuário** (`abx_k_…`, mostrado uma vez; o rótulo diz de quem
   é). A página do hub (`/hub/`, como dono) também gera:

   ```bash
   kubectl -n agentbox exec deploy/agentbox-pool-hub -- /agentbox-hub pool token ana-laptop
   ```

4. **Conectar o AgentBox de cada usuário** ao pool, com o endereço do hub
   (`hub.url`) e o token (colado quando o comando espera):

   ```bash
   agentbox pool connect ict-us-dev https://agentbox-pool.<domínio> --token-stdin
   ```

5. **Colocar um projeto no pool**: é isso que autoriza os agentes do projeto a
   rodar lá (ou pelas configurações do projeto no app):

   ```bash
   agentbox project placement <projeto> pool:ict-us-dev
   agentbox pool list   # confere pools, projetos servidos e colocados
   ```

   Um projeto que escolheu o pool também pode mandar um agente só para lá com
   `agentbox create --placement pool:ict-us-dev`.

## Os cinco workflows do padrão

- **validate**: em cada PR, `helm dependency build`, `helm lint --strict` e
  `helm template` de todo `apps/<app>/<env>/`, os mesmos comandos de
  [Verificar localmente](#verificar-localmente).
- **resources**: comenta no PR o que cada ambiente vai aplicar (kinds, imagens,
  nodeSelectors, requests), para revisar objetos em vez de valores.
- **release**: no `main`, cria a tag `<app>-<env>-<versão do Chart.yaml>` de cada
  ambiente alterado e falha se a versão não foi incrementada. Não faz deploy: o
  Argo CD segue o `main`.
- **generate_sync_table**: regenera `SYNC.md` com app, ambiente, namespace,
  dependência e versão, e commita no `main`.
- **apim**: **não se aplica**. O hub é acessado direto em `hub.url` pelos
  daemons do AgentBox e pelos runners, por túneis WebSocket longos (yamux), com
  tokens próprios (`abx_k_…`, `abx_q_…`). Um gateway na frente só acrescenta um
  salto que corta streams ociosos, sem nada para autenticar, e o RODC on-prem não
  tem APIM. O arquivo existe só para manter o conjunto igual ao padrão e não faz
  nada.

## Node pools

Runners, hub e Postgres usam `nodeSelector: {agentpool: linpla}`, como o
`ondemand-test` do padrão. Os nodeSelectors do chart (arm64, `agentbox.io/pool`
do AKS) e as tolerations de Spot foram removidos (`null`/`[]`).

Variante **on-demand** (pool `linplod`): o cluster move para lá o pod com o label
`compute.stefanini.com/priority: ondemand`. Para os runners, descomente
`runner.podLabels` em `values.yaml`. O chart não tem `podLabels` para hub e
Postgres, que são os que mais se beneficiariam de nós on-demand por serem
longevos. Se o RODC permitir selecionar `agentpool: linplod` direto, troque o
nodeSelector deles (pendência abaixo).

## Pendências (doc RODC)

O Kelvin vai colar o conteúdo destas duas wikis (precisam de login):

- https://support.saiapplications.com/wiki/documentation/infrastructure/rodc-kubernetes-more/cluster-access-ict-us-dev-rodc-on-prem-kubernetes
- https://support.saiapplications.com/wiki/documentation/infrastructure/rodc-kubernetes-more/how-to-deploy-an-app-to-ict-us-dev

Valores a preencher a partir delas (todos marcados `PENDENTE: doc RODC` em
`values.yaml`):

| Valor | Placeholder | O que decidir |
|---|---|---|
| `hub.ingress.className` | `pendente-rodc` | IngressClass do ict-us-dev |
| `hub.ingress.host`, `hub.url`, `tls[].hosts` | `agentbox-pool.pendente-rodc.example` | domínio e registro DNS |
| `hub.ingress.annotations`, `tls[].secretName` | `{}`, `agentbox-pool-tls` | como o certificado é emitido (cert-manager/ClusterIssuer ou wildcard existente) e timeouts de WebSocket do controller (ex.: ingress-nginx `proxy-read-timeout`/`proxy-send-timeout` 3600) |
| `database.postgres.persistence.storageClassName` | `pendente-rodc` | StorageClass para o PVC do Postgres (`""` = padrão do cluster) |
| `hub.image`, `runner.image`, `imagePullSecrets` | `acrinnovationcloud.azurecr.io/agentbox/...`, `acr-pull` | de qual registry o cluster puxa e com que credencial |
| `database.postgres.image` | `docker.io/library/postgres` | se o cluster alcança o Docker Hub |
| `runner.docker.enabled` | `true` | se o namespace pode rodar pods privilegiados |
| `runner.networkPolicy` | ligado | se o CNI aplica NetworkPolicy e se o DNS do cluster tem `k8s-app: kube-dns` em `kube-system` |
| `hub.nodeSelector`, `database.postgres.nodeSelector` | `agentpool: linpla` | se hub e Postgres podem ir para `linplod` |
| `argocd.yaml` `environments` | `ict-us-dev` | nome que o registro do Argo CD espera (`ict-dev`?) |
| `keda.maxReplicaCount` | `10` | quantos runners simultâneos o `linpla` comporta (cada um pede 200m CPU, 2Gi RAM, 5Gi de disco) |
