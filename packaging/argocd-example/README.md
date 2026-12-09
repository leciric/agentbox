# agentbox-pool no ict-us-dev via Argo CD (exemplo GitOps)

Este diretório é um **exemplo** do que vai no repositório GitOps da organização,
no formato do `stefanini-applications/igor-test-argocd`. Ele não roda daqui: o
GitHub só lê `.github/` na raiz de um repositório. Copie o conteúdo de
`packaging/argocd-example/` para a raiz do repositório GitOps.

> **Atenção: `ict-dev` no `argocd.yaml`, `ict-us-dev` na pasta.** O ambiente em
> `argocd.yaml` é o alias do cluster no Argo CD (`environments: [ict-dev]`), e a
> pasta do app é `apps/agentbox-pool/ict-us-dev/`. Os nomes são diferentes **de
> propósito**. Se forem trocados (ou igualados), **nada é implantado e o pipeline
> continua verde**: confira no Argo CD que o app apareceu, não só o CI.

## O cluster

| | |
|---|---|
| O quê | Nutanix NKP on-prem, no datacenter do RODC (não é AKS) |
| Nome no Argo CD | `ict-us-dev` |
| Nome kube / Azure Arc | `nkp-ict-us-innovations-dev` |
| Versão | Kubernetes v1.34.3, 3 control-plane + 3 workers |
| Argo CD | `argocd.saiapplications.com`, ligado ao cluster por Azure Arc / argocd-agent |
| Nome do app no Argo CD | `<namespace>-<app>-ict-us-dev`, aqui `agentbox-agentbox-pool-ict-us-dev` |
| KEDA | já instalado (`devops-keda-ict-us-dev`, via alerting-argocd `tools/keda/ict-us-dev`) |
| Kyverno | instalado, com políticas |
| Registry | só `acrinnovationcloud.azurecr.io`, com pull secret já copiado para todo namespace |
| Exposição | HTTPRoute (Gateway API); sem ingress do standard-service nem DNS interno |

Documentação: `stefanini-applications/cloud-support-docs`,
`docs/documentation/infrastructure/rodc-kubernetes-more/`.

```
apps/agentbox-pool/ict-us-dev/
  Chart.yaml     chart guarda-chuva: depende de agentbox-pool (OCI, acrinnovationcloud)
  values.yaml    valores do ict-us-dev, sob a chave agentbox-pool:
argocd.yaml      namespace (agentbox) e environments: [ict-dev]
.github/workflows/
  validate.yml             helm dependency build + lint + template de cada ambiente
  resources.yml            comenta no PR os objetos, imagens, nodeSelectors e requests
  release.yml              no main, cria a tag <app>-<env>-<versão> do que mudou
  generate_sync_table.yml  gera SYNC.md (app, ambiente, dependência, versão)
  apim.yml                 não se aplica: veja abaixo
  mirror.yml               (extra) copia chart e imagens para o acrinnovationcloud
```

## Chart e imagens: só acrinnovationcloud

O cluster só puxa de `acrinnovationcloud.azurecr.io`. O AgentBox publica o chart e
as imagens no GHCR (workflow `Pool images`, `.github/workflows/pool-images.yml` do
leciric/agentbox), que o cluster não alcança. Por isso o `mirror.yml` (disparo
manual com a versão) copia tudo para o ACR antes de cada versão nova:

| O quê | Origem do espelho (GHCR) | Usado no deploy |
|---|---|---|
| chart | `oci://ghcr.io/leciric/charts/agentbox-pool` | `oci://acrinnovationcloud.azurecr.io/charts/agentbox-pool` |
| hub | `ghcr.io/leciric/agentbox-hub:<versão>` | `acrinnovationcloud.azurecr.io/agentbox/agentbox-hub:<versão>` |
| runner | `ghcr.io/leciric/agentbox-runner:<versão>` | `acrinnovationcloud.azurecr.io/agentbox/agentbox-runner:<versão>` |
| postgres (só na alternativa no cluster) | `docker.io/library/postgres:17-alpine` | `acrinnovationcloud.azurecr.io/agentbox/postgres:17-alpine` |

O chart usa `helm pull`/`helm push`, e as imagens usam `crane copy`, que mantém as
duas arquiteturas e os digests. **As imagens do hub e do runner têm build amd64**
(e arm64): conferido com `docker buildx imagetools inspect` em
`0.19.0-nightly.20261208.239`.

A versão do chart é a do release ou nightly do AgentBox, sem o `v`, e as tags das
imagens são essa mesma versão por padrão. Hoje só existem nightlies do pool: o
exemplo fixa `0.19.0-nightly.20261208.239`. Troque por `0.19.0` quando sair,
espelhando antes.

## Verificar localmente

Com helm 3.22 e `helm registry login acrinnovationcloud.azurecr.io`:

```bash
cd apps/agentbox-pool/ict-us-dev
helm dependency build .
helm lint --strict . -f values.yaml
helm template agentbox-pool . -n agentbox -f values.yaml
```

Só para teste local, antes de o espelho existir ou sem acesso ao ACR, dá para
renderizar contra o GHCR (não faça commit desta troca):

```bash
sed -i 's#oci://acrinnovationcloud.azurecr.io/charts#oci://ghcr.io/leciric/charts#' Chart.yaml
helm dependency build . && helm template agentbox-pool . -n agentbox -f values.yaml
```

Foi assim que este PR verificou os arquivos. O resultado tem Deployment (hub, 2
réplicas), HTTPRoute, ScaledJob + TriggerAuthentication, NetworkPolicies, PDB,
Service e ServiceAccount. Não sobra nenhum nodeSelector (nem arm64 nem do AKS), e
só aparecem imagens do acrinnovationcloud. A alternativa de Postgres no cluster e a
variante sem Docker também renderizam. Todas as chaves usadas existem no
`values.yaml` do chart publicado; o `values.schema.json` do chart não recusa chaves
desconhecidas, por isso isso foi conferido à mão.

## Pré-requisitos (alguém precisa criar)

1. **Acesso kubectl ao ict-us-dev**: VPN stf + um kubeconfig pessoal (uma
   ServiceAccount em `cluster-access`) emitido pelo time de Cloud/DevOps. Precisa
   dele para criar os Secrets e rodar os passos de [Depois do deploy](#depois-do-deploy).
2. **Repositório GitOps** com este conteúdo na raiz, e os secrets de Actions
   `ACR_USERNAME`/`ACR_PASSWORD` (pull) e, para o `mirror.yml`,
   `ACR_PUSH_USERNAME`/`ACR_PUSH_PASSWORD` (push em `charts/` e `agentbox/` no
   acrinnovationcloud).
3. **Registro no Argo CD** do repositório e do `argocd.yaml`, como os outros apps
   do padrão. O app aparece como `agentbox-agentbox-pool-ict-us-dev` em
   `argocd.saiapplications.com`. Lembre do aviso `ict-dev` × `ict-us-dev` no topo.
4. **Namespace `agentbox`** (o do `argocd.yaml`), se o registro não o criar. Com
   `runner.docker.enabled: true`, o Pod Security do namespace precisa permitir
   pods privilegiados (veja [Kyverno](#kyverno-conferir-no-primeiro-sync)).
5. **KEDA**: nada a fazer, já está no cluster. O chart nunca instala KEDA:
   `keda.enabled: true` só cria o ScaledJob e o TriggerAuthentication para o KEDA
   existente. Não há `keda.install` no chart.
6. **Banco: Azure Database for PostgreSQL** (opção principal), alcançado pela
   VPN / Private Resolver, com o DSN num Secret criado à mão:

   ```bash
   kubectl -n agentbox create secret generic agentbox-pool-dsn \
     --from-literal=dsn='postgres://<usuário>:<senha>@<servidor>.postgres.database.azure.com:5432/agentbox?sslmode=require'
   ```

   O servidor precisa de um banco `agentbox` e de um usuário com permissão de
   criar tabelas (o hub roda as migrações ao subir).
7. **Segredo interno entre réplicas do hub**. O Argo CD não usa o `lookup` do
   Helm, então o chart não consegue gerar esse segredo e guardá-lo sozinho:

   ```bash
   kubectl -n agentbox create secret generic agentbox-hub-internal \
     --from-literal=secret="$(openssl rand -hex 24)"
   ```

8. **Runner secret** (`abx_q_…`, Secret `agentbox-runner`, chave `secret`): só
   existe depois que o hub sobe, porque é o hub que o gera. Veja
   [Depois do deploy](#depois-do-deploy). Até lá o ScaledJob existe, mas nenhum
   runner é criado, porque não há placement na fila.
9. **Gateway do HTTPRoute**: o host sugerido é
   `agentbox.dev.ict.saiapplications.com`, no mesmo esquema do
   `nginx.dev.ict.saiapplications.com` (perrotti-argocd,
   `apps/nginx-arc-test/ict-us-dev`). Falta o nome e o namespace do Gateway
   (pendência abaixo).

### Lacunas do chart

- **Sem workload identity e sem Key Vault.** O padrão do cluster para o Azure
  PostgreSQL é workload identity (`global.identity.workloadIdentity` com
  `clientId`, `podIdentityLabel` vazio, e a federação da identidade com o cluster
  no `resources.yaml` do tenant). O `agentbox-pool` não suporta isso: o hub não
  tem ServiceAccount própria nem anotações ou labels de pod para isso, e só
  autentica no Postgres com a senha do DSN (`AGENTBOX_HUB_DB`), sem token do
  Entra. Por isso o DSN vai num Secret existente
  (`database.external.existingSecret`). Para usar workload identity seriam
  necessárias mudanças no chart (ServiceAccount do hub com
  `azure.workload.identity/client-id`, label `azure.workload.identity/use`) **e**
  no hub (autenticar no Postgres com token do Entra). Se o cluster tiver External
  Secrets Operator ou o Secrets Store CSI, o Secret `agentbox-pool-dsn` pode vir
  do Key Vault por eles, sem mudar o chart.
- **Postgres no cluster sem Secret existente.** Na alternativa no cluster, a
  senha precisa ficar em `database.postgres.password` (vazia, viraria uma nova a
  cada sync e o hub perderia o banco). O chart não aceita um Secret existente
  para ela.

## Kyverno: conferir no primeiro sync

O Cloud (Igor) confirmou que o Kyverno do cluster não bloqueia o runner. Mesmo
assim, no primeiro sync e no primeiro agente colocado no pool, confira que os
pods do runner foram criados:

```bash
kubectl -n agentbox get events --field-selector reason=PolicyViolation
kubectl -n agentbox get policyreports
kubectl -n agentbox get jobs,pods -l app.kubernetes.io/component=runner
```

Para referência, o que o chart renderiza no runner: o container `runner` roda
como root (cria o usuário do agente com `useradd`, escreve o sudoers dele e roda
os comandos com `runuser`; o agente tem sudo). Com `runner.docker.enabled: true`
ele tem `securityContext: {privileged: true}`. Não há securityContext de pod nem
hostPath, e os volumes são todos `emptyDir`. Com `runner.docker.enabled: false`,
o container não tem securityContext e não fica privilegiado, mas continua rodando
como root, e os agentes ficam sem Docker. O hub roda como não-root (65532), com
`readOnlyRootFilesystem`, `drop: [ALL]` e seccomp `RuntimeDefault`.

## Depois do deploy

Os comandos abaixo são os do CLI (`internal/cli/pool.go`, `project.go`) e do hub
(`hub/cmd/agentbox-hub`), com os nomes de objeto que este `values.yaml` gera
(`fullnameOverride: agentbox-pool`). Precisam do acesso kubectl (pré-requisito 1).

1. **Dono do hub.** No primeiro start o hub imprime um link de setup de uso
   único (`kubectl -n agentbox logs deploy/agentbox-pool-hub`). Quem abrir
   primeiro vira o dono. Para gerar outro:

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

4. **Conectar o AgentBox de cada usuário** ao pool, com o endereço do hub e o
   token (colado quando o comando espera):

   ```bash
   agentbox pool connect ict-us-dev https://agentbox.dev.ict.saiapplications.com --token-stdin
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
  [Verificar localmente](#verificar-localmente). Ele não detecta a troca
  `ict-dev` × `ict-us-dev`.
- **resources**: comenta no PR o que cada ambiente vai aplicar (kinds, imagens,
  nodeSelectors, requests), para revisar objetos em vez de valores.
- **release**: no `main`, cria a tag `<app>-<env>-<versão do Chart.yaml>` de cada
  ambiente alterado e falha se a versão não foi incrementada. Não faz deploy: o
  Argo CD segue o `main`.
- **generate_sync_table**: regenera `SYNC.md` com app, ambiente, namespace,
  dependência e versão, e commita no `main`.
- **apim**: **não se aplica**. O hub é acessado direto pelo HTTPRoute pelos
  daemons do AgentBox e pelos runners, por túneis WebSocket longos (yamux), com
  tokens próprios (`abx_k_…`, `abx_q_…`). Um gateway de API na frente só
  acrescenta um salto que corta streams ociosos, sem nada para autenticar. O
  arquivo existe só para manter o conjunto igual ao padrão e não faz nada.

## Node pools

Nenhum nodeSelector. O cluster remove automaticamente seletores do AKS
(`agentpool`), então `linpla`/`linplod` e o label `ondemand` não se aplicam. Os
`null` em `values.yaml` só apagam os padrões do chart (`kubernetes.io/arch: arm64`
e `agentbox.io/pool`, que o Helm manteria ao mesclar os mapas), e os `[]` apagam
as tolerations de Spot.

## Pendências

| Valor | Placeholder | O que falta |
|---|---|---|
| `hub.httpRoute.parentRefs[0].name` / `.namespace` (e `sectionName`, se houver) | `pendente-gateway` / `pendente-gateway-ns` | o Gateway a que o `nginx-arc-test` do perrotti-argocd se liga |
| `hub.httpRoute.envoyTrafficPolicy` | desligado | qual implementação é o Gateway. Os túneis precisam de request timeout zero e idle timeout longo: se for Envoy Gateway, ligue isto; se não, configure o equivalente da implementação |
| registro DNS de `agentbox.dev.ict.saiapplications.com` e certificado | — | se o wildcard `*.dev.ict.saiapplications.com` do Gateway já cobre (como em `nginx.dev…`) ou se precisa de um registro novo |
| `database.postgres.persistence.storageClassName` (só na alternativa no cluster) | `pendente-rodc` | a storage class local não está documentada |
| `runner.networkPolicy.dns` | padrão do chart (`k8s-app: kube-dns` em `kube-system`) | conferir os labels do DNS do NKP; se diferirem, os runners ficam sem DNS |
| `keda.maxReplicaCount` | `10` | quantos runners simultâneos os 3 workers comportam (cada um pede 200m CPU, 2Gi RAM, 5Gi de disco) |
| servidor Azure PostgreSQL | — | servidor, banco `agentbox`, usuário e rota pela VPN / Private Resolver a partir do cluster |
