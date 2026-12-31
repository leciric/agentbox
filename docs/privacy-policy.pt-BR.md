# Política de privacidade do AgentBox

*[English](privacy-policy.md)*

> **RASCUNHO: ainda não está em vigor.** Cada **[GAP n]** abaixo é uma lacuna que o responsável pela
> publicação ainda precisa preencher. Não informe esta página a uma loja, nem remova este aviso,
> enquanto restar alguma.

**Vigência a partir de:** **[GAP 1: a data da publicação]**

Esta política cobre o **AgentBox**: o **aplicativo AgentBox para celular** (iOS e Android), o
aplicativo para computador, a ferramenta de linha de comando e o daemon, e os serviços on-line por
trás deles: o **AgentBox Connect** (`connect.useagentbox.dev`), o servidor de atualizações do
aplicativo para celular, a lista de versões em `downloads.useagentbox.dev` e o serviço de
atualização, uso e relatórios em `useagentbox.dev`.
[What AgentBox sends](privacy.md) (em inglês) lista cada campo que o lado do computador nos envia.

## Quem somos

O AgentBox é publicado por **LEANDRO CIRIC DE SOUZA TECNOLOGIA DA INFORMACAO LTDA** (nome fantasia
**Linting**, <https://linting.dev>), empresa brasileira, "nós" a seguir. Somos o controlador dos
dados pessoais que esta política diz que recebemos.

- Contato de privacidade, para qualquer dúvida ou pedido: **leandro@linting.dev**
- **[GAP 2: CNPJ e endereço, e o nome do encarregado pelo tratamento de dados pessoais, se houver
  um]**

## Em resumo

- Seus projetos, código e chats ficam nos seus próprios computadores. O aplicativo para celular
  conversa com esses computadores.
- Só recebemos dados para: uma conta do AgentBox Connect, se você criar uma; entregar atualizações
  do aplicativo e notificações push; estatísticas de uso anônimas; e relatórios de erros e problemas.
- Não temos anúncios, identificadores de publicidade nem rastreamento entre aplicativos ou sites de
  outras empresas, e nada no código vende dados pessoais.
- As ferramentas de IA que você conecta recebem o que você e seus agentes enviam a elas, nas suas
  próprias contas.

## O aplicativo para celular

### O que fica entre o seu celular e o seu computador

Mensagens, fotos, respostas e tudo o mais que você faz no aplicativo vão para o daemon do AgentBox no
computador que você pareou ou em que entrou, e o que você lê vem dele. O caminho é a sua rede local, o
seu próprio túnel ou hub, ou o AgentBox Connect. Na rede local a conexão pode ser HTTP simples, que
outras pessoas nessa rede poderiam ler; os endereços de internet que o AgentBox cria usam HTTPS.

No celular, o aplicativo guarda:

- as chaves e os tokens dos seus computadores e da sua conta do Connect, e pequenas preferências, no
  Keychain do iOS ou em armazenamento do Android criptografado com o Android Keystore;
- uma cópia dos chats e listas recentes (até 40 chats por computador), mensagens ainda não enviadas e imagens
  já vistas, no cache privado do aplicativo.

Desparear ou sair remove os tokens, e o aplicativo então apaga os chats guardados de computadores que
não conhece mais. Desinstalar remove os arquivos do aplicativo; no iPhone, itens do Keychain podem
permanecer depois disso, então saia da conta ou despareie antes.

### Permissões

| Permissão | Para que serve |
| --- | --- |
| Câmera | Ler o QR code de pareamento e tirar uma foto que você envia num chat |
| Fotos | Somente as imagens que você escolhe para enviar num chat |
| Microfone e reconhecimento de fala | Ditar uma mensagem, só depois que você toca no microfone |
| Notificações | Avisar quando um agente precisa de você, termina ou falha |
| Rede local (iOS) | Alcançar o seu computador |

Cada uma é pedida pelo sistema, e você pode recusar ou retirar nas configurações do celular. O
aplicativo não pede sua localização nem seus contatos.

**O ditado** usa o reconhecimento de fala do próprio celular: o da Apple no iOS, normalmente o do
Google no Android. O aplicativo pede o reconhecimento no próprio aparelho quando ele é compatível.
Quando não é, a Apple ou o Google podem receber o áudio para transcrevê-lo, segundo as políticas
deles. Nós nunca recebemos o áudio.

### Notificações push

Se você permitir notificações, o aplicativo entrega à **Expo** (650 Industries, Inc.), o serviço de
push que usamos, o token de push do seu celular emitido pela Apple ou pelo Google, um ID de
instalação aleatório e o identificador do aplicativo. A Expo devolve um token, que o aplicativo
entrega ao seu computador com o seu fuso horário, suas escolhas de notificação e o horário de
silêncio. Nós não recebemos esse token.

O seu computador envia cada notificação à Expo, que a repassa à **Apple** ou ao **Google** para
entrega. Ela contém um título e um texto curto, que podem incluir o nome de um projeto, agente ou
pull request e uma linha do que um agente disse, perguntou ou quer executar. Para interromper isso,
desative as notificações nas configurações do celular ou escolha os tipos que quer receber em
**Este celular**, no aplicativo.

### Atualizações do aplicativo

O aplicativo consulta o nosso servidor, `mobile-updates.useagentbox.dev`, ao abrir e quando você
volta a ele. O pedido leva um ID aleatório criado para aquela instalação, a plataforma, a versão de
runtime, o canal e a atualização atual do aplicativo e, depois de uma falha, até 1.024 caracteres do
texto do erro. O código do servidor não grava nada disso em banco de dados; os registros de acesso
estão em [Por quanto tempo guardamos](#por-quanto-tempo-guardamos).

O aplicativo para celular não tem análise de uso própria. O que você faz nele pode ser contado pelas
estatísticas de uso anônimas do seu computador, descritas abaixo.

## AgentBox Connect

O Connect é opcional. Ele permite que seus dispositivos encontrem seus computadores. Você entra com o
**GitHub** ou o **Google**, conforme a página de entrada oferecer, e nós recebemos e guardamos:

- seu e-mail, nome, endereço da foto de perfil, e seu ID e nome de usuário nesse provedor (nunca
  vemos sua senha);
- de cada computador: nome, chave pública, endereço, versão do AgentBox, quando foi adicionado e
  quando foi visto pela última vez;
- de cada dispositivo conectado: nome, impressão digital da chave, e quando foi adicionado e usado
  pela última vez;
- de cada hub que você adiciona: nome, endereço e chave pública.

Os tokens de sessão e de dispositivo são guardados apenas como hashes. A parte web usa dois cookies,
ambos necessários para você entrar: um dura 30 dias, o outro 10 minutos.

O serviço apresenta seus dispositivos aos seus computadores e nunca recebe seus chats. Já o tráfego
entre eles passa por um túnel da **Cloudflare** que criamos para cada computador. A Cloudflare o
transporta para nós, e encerra e refaz a criptografia no caminho.

**Hubs.** Um hub é um servidor mantido por você ou pela sua organização. Quem o mantém é responsável
pelos dados que estão nele: contas, computadores, dispositivos e, para agentes colocados nele, o
trabalho deles. Consulte essa pessoa ou organização.

## O aplicativo para computador, a linha de comando e o daemon

Eles rodam no seu computador e guardam ali seus projetos, chats, configurações e credenciais. Eles nos enviam:

- **Verificação de atualizações**, ativada por padrão: um ID de instalação aleatório, a versão do
  AgentBox, o sistema operacional e o tipo de processador. Enquanto ela está ativada, o AgentBox
  também lê a cada hora a nossa lista pública de versões em `downloads.useagentbox.dev`, sem
  acrescentar nada sobre você ao pedido.
- **Estatísticas de uso anônimas**, ativadas por padrão: o mesmo ID e os mesmos campos, com contagens
  dos recursos usados e eventos técnicos, como quanto um turno demorou, quantos tokens usou, quantos
  projetos e agentes existem, o estado da máquina virtual do AgentBox e erros sem nomes, caminhos
  e endereços. Cada evento leva também o fuso horário do seu computador, em horas inteiras em relação
  ao UTC, e o nosso servidor registra o país e o estado ou região de onde veio, obtidos a partir da
  conexão. Nunca contêm seus prompts, código ou nomes de projetos.
- **Relatórios de erros**, ativados por padrão: quando o AgentBox falha ou encontra um erro
  inesperado, o erro, onde ocorreu e detalhes técnicos, com o mesmo ID e os mesmos campos. Se o
  daemon parou sem explicação, isso inclui o final do log dele e as mensagens do sistema sobre falta
  de memória. Tokens, e-mails e pastas pessoais
  são retirados antes, automaticamente; outros textos de um erro ou de uma linha de log ainda podem permanecer.
- **Relatórios de problemas**, só quando você envia um: sua mensagem e os logs que escolher incluir,
  que você vê por inteiro antes.

Desative cada um dos três primeiros em **Configurações → Geral** no computador. `DO_NOT_TRACK=1`
desativa os três.

O ID aleatório não é seu nome nem seu e-mail, e não o ligamos a uma conta do Connect. Onde a lei o
considera dado pessoal, nós também o tratamos assim.

## Por que usamos e com qual base legal

As bases são as da LGPD (Lei 13.709/2018, art. 7º) e do GDPR (art. 6º).

| Finalidade | Dados | Base legal |
| --- | --- | --- |
| Manter sua conta do Connect e alcançar seus computadores | Dados do Connect | Execução do nosso contrato com você |
| Entregar as notificações que você permitiu | Token de push, ID de instalação, texto da notificação | Execução do nosso contrato com você; a permissão pode ser retirada por você |
| Entregar atualizações do aplicativo e saber que uma falhou | Dados do pedido de atualização | Legítimo interesse em um aplicativo seguro e que funcione |
| Verificação de atualizações, estatísticas de uso e relatórios de erros | Os listados acima | Legítimo interesse em contar instalações e em corrigir e melhorar o AgentBox; você pode se opor desativando-os |
| Responder a um relatório de problema ou a um pedido | O que você nos envia | Seu consentimento, dado ao enviar; obrigação legal nos pedidos de privacidade |

Não tomamos decisões automatizadas sobre você com esses dados.

## Quem recebe

- **Cloudflare**: executa o Connect, seu banco de dados e seus túneis, o servidor de atualizações do
  aplicativo para celular e o `downloads.useagentbox.dev`, ao qual o AgentBox e seus scripts de
  instalação pedem a lista de versões. **[GAP 3: confirmar quem hospeda o serviço de atualização, uso e
  relatórios em `useagentbox.dev`, e qualquer outro fornecedor que possa ver esses dados]**
- **Expo, Apple e Google**: notificações push, e Apple ou Google no ditado, como explicado acima.
- **GitHub ou Google**: a entrada no Connect.
- **Os provedores de IA que você conecta**: o AgentBox executa o Claude Code, o Codex, o OpenCode, o
  Cursor, o Gemini CLI e o GitHub Copilot CLI em seu nome. Prompts, código, arquivos e imagens que
  você ou seus agentes usam vão do seu computador ou dos agentes dele para os provedores por trás das
  ferramentas que você escolheu, na sua conta e segundo os termos deles. Se você adicionar uma chave
  da OpenAI ou da ElevenLabs para o ditado no computador, sua gravação vai para essa empresa. Nada
  disso vem para nós.
- **Outros serviços que você conecta**, como o GitHub ou um conector, da mesma forma.
- **Servidores de download**, como os do GitHub, veem seu endereço IP quando o AgentBox baixa algo.
- **Autoridades**, quando a lei exigir.

Como em qualquer serviço on-line, quem recebe um pedido vê o endereço IP de onde ele veio.

## Por quanto tempo guardamos

| Dados | Prazo |
| --- | --- |
| Connect: computadores, dispositivos e hubs | Até você desvincular, sair ou remover |
| Connect: conta e identidades de entrada | Até a conta ser excluída (veja abaixo) |
| Connect: sessões do site | 30 dias |
| Connect: códigos de entrada e pedidos de vínculo | Minutos; apagados em até cerca de duas horas após expirar |
| Estatísticas de uso à espera no seu computador | Até o envio, no máximo 31 dias |
| Relatórios de problemas e erros que recebemos | **[GAP 4: confirmar 90 dias]** |
| Estatísticas de uso, eventos e IDs de instalação que recebemos | **[GAP 5: por quanto tempo, e se o endereço IP é gravado]** |
| Registros de acesso dos nossos serviços na Cloudflare | **[GAP 6: por quanto tempo a Cloudflare os guarda e o que contêm]** |
| Cópias de segurança de qualquer um deles | **[GAP 7: se existem e por quanto tempo]** |

Os dados nos seus computadores e no seu celular ficam até você apagá-los.

## Segurança

Nossos serviços on-line usam HTTPS. O Connect guarda tokens como hashes e liga cada um a uma chave no
seu dispositivo; um computador pode exigir a sua aprovação para cada dispositivo novo. As
atualizações do aplicativo são assinadas, e ele recusa as que não forem. O celular guarda os tokens
no armazenamento seguro do sistema. Nenhum sistema é perfeitamente seguro: informe uma vulnerabilidade como diz a
[política de segurança](../SECURITY.md) (em inglês).

## Seus direitos

Pela LGPD (art. 18), você pode nos pedir que confirmemos se tratamos seus dados; que demos acesso a
eles, os corrijamos ou os levemos a outro fornecedor; que anonimizemos, bloqueemos ou eliminemos os
desnecessários ou tratados de forma ilícita; que eliminemos os tratados com seu consentimento; e que
informemos com quem os compartilhamos. Você pode revogar o consentimento e se opor ao tratamento. O
GDPR dá direitos semelhantes, incluindo o de limitação, a quem está no Espaço Econômico Europeu e no
Reino Unido.

**Para exercê-los**, escreva para **leandro@linting.dev** a partir do e-mail da sua conta do Connect. É gratuito. Para
estatísticas de uso ou relatórios, inclua o seu ID de instalação, pois não temos outra forma de
encontrá-los. Podemos pedir o necessário para confirmar que é você. **[GAP 8: o prazo de resposta aos
pedidos]**

Você também pode reclamar à Autoridade Nacional de Proteção de Dados (ANPD,
<https://www.gov.br/anpd>) ou, na Europa, à autoridade local.

### Excluir sua conta e os dados dela

- **Você mesmo, a qualquer momento**, em <https://connect.useagentbox.dev>: desvincule computadores,
  desconecte dispositivos e remova hubs. Isso apaga os registros deles.
- **A conta em si**: em <https://connect.useagentbox.dev/delete-account>, ou em **Excluir conta** no
  aplicativo do celular ou em Configurações → Locais no do computador. Você entra de novo e
  confirma, e ela é excluída na hora: seu nome, e-mail e foto, seu login do GitHub ou do Google, os
  dispositivos e computadores conectados a ela, os endereços deles e os hubs dela. Não guardamos
  nenhuma cópia de propósito. O que resta nos backups do banco de dados e nos registros de acesso do
  nosso provedor expira sozinho, nos prazos indicados acima. Se você não consegue mais entrar,
  escreva para **leandro@linting.dev** a partir do e-mail da conta.
- **No celular**: saia da conta ou despareie e depois desinstale o aplicativo.
- **No computador**: desinstalar o AgentBox e apagar os dados dele remove o que ele guardava ali.

## Crianças e adolescentes

O AgentBox é uma ferramenta para desenvolvedores de software. Não é dirigido a crianças, e não
coletamos dados delas conscientemente. Se você acredita que uma criança nos forneceu dados, escreva
para nós e os apagaremos. **[GAP 10: confirmar a idade mínima, de acordo com a classificação indicativa
informada às lojas]**

## Transferências internacionais

Estamos no Brasil, e as empresas citadas acima tratam dados nos Estados Unidos e em outros países,
então seus dados podem sair do seu. **[GAP 11: a região dos nossos bancos de dados e a garantia usada
para as transferências segundo o art. 33 da LGPD e o capítulo V do GDPR, como cláusulas-padrão
contratuais]**

## Mudanças nesta política

Quando esta política mudar, atualizaremos esta página e a data de vigência; as versões anteriores
ficam no [histórico da página](https://github.com/leciric/agentbox/commits/main/docs/privacy-policy.pt-BR.md).
**[GAP 12: como as pessoas são avisadas de uma mudança importante]**
