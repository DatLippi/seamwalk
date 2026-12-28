<!-- translated-from: README.md sha256:b61ca4e80edb -->
<img src="internal/gui/web/icon.svg" alt="" width="72" height="72">

# seamwalk

<!-- languages:start -->
[English](README.md) · [Deutsch](README.de.md) · [Español](README.es.md) · **Português (BR)**
<!-- languages:end -->

<p align="center">
  <a href="docs/media/seamwalk-film.mp4"><img src="docs/media/seamwalk-film.gif" alt="seamwalk: um mouse e um teclado controlam um notebook de 13″, um desktop e um notebook de 17″; digitação, copiar e colar e arquivos atravessam as costuras" width="800"></a>
</p>

Mouse, teclado, área de transferência, arquivos e ditado entre várias máquinas Linux – configurado com um código de 6 dígitos, tão fácil quanto "Mouse without Borders".

> **Estado dos testes:** Em duas máquinas reais com Hyprland, cada uma com um monitor, foram confirmados a passagem de ida e volta, o freio de emergência (Pause e Esc três vezes), digitar, rolar, clicar, arrastar, a área de transferência e os arquivos
> (`docs/reports/2026-12-08-first-real-run.md`, a mais recente com o estado após a rodada 2 de revisão). **Testado em dois desktops Sway invisíveis (`tests/headless.sh`), ainda não em hardware real:** o layout de teclado que viaja junto (AltGr, Shift, Z/Y), a repetição de teclas, Esc após cliques e rolagem, ir e voltar várias vezes, a tela de bloqueio dos dois lados, vários monitores inclusive desconectar e reconectar, a passagem em diagonal (sai pela esquerda, entra por baixo). **Testado apenas contra simulações:** a supressão de atalhos de teclado durante uma visita, um tempo limite mais curto após uma queda do Wi-Fi. **Testado apenas em máquinas virtuais e contêineres:** o mouse no KDE Plasma 6.8 e no GNOME 51 (`docs/reports/2026-12-28-portal-spike.md`, `tests/headless-portal.sh`). Ainda falta o X11 (ver "Limites").

```
  ┌───────────┐    ┌───────────────┐    ┌─────────┐
  │ machine-b │ ◀▶ │ ▸ machine-a ◂ │ ◀▶ │ laptop  │
  └───────────┘    └───────────────┘    └─────────┘
```

- **O mouse atravessa a borda, o teclado acompanha.** O seamwalk faz isso sozinho, sem programa extra: uma faixa estreita na borda da tela captura o ponteiro, e o fluxo passa pelo mesmo canal protegido de tudo o mais (Wayland: Hyprland e Sway; outros desktops wlroots não foram testados). O seu layout de teclado vai junto: a outra máquina digita exatamente como o seu próprio teclado, mesmo que o layout dela seja outro (AltGr, Z/Y, Shift+2). O freio de emergência devolve o mouse na hora: Pause ou Esc três vezes em menos de um segundo (ambos configuráveis).
- **Disposição:** `seamwalk arrange laptop right` – a outra máquina assume o lado oposto sozinha. Em canto também funciona: `seamwalk arrange laptop left --there bottom` (aqui à esquerda, lá a borda de baixo), se as duas tiverem a versão 0.3.0 ou mais nova. Uma máquina por borda: o pareamento e o `arrange` recusam um lado ocupado, e o `seamwalk check` aponta dois vizinhos na mesma borda que sobraram de uma versão antiga.
- **Área de transferência:** Ctrl+C aqui, Ctrl+V ali; texto e imagens (um formato por cópia: texto, se for oferecido, senão a imagem – uma célula de tabela chega como texto), até 20 MB, sem eco. Listas de arquivos (arquivos copiados) não são enviadas nem aceitas.
  Arquivos copiados no gerenciador de arquivos não viajam – para eles existe `seamwalk send`.
- **Arquivos:** `seamwalk send ferias.jpg` vai para `~/Downloads/seamwalk/` da máquina onde está o mouse – ou onde ele estava há pouco, na última que ele visitou; com `--to NOME` você mesmo indica o destino. Só você pode ler os arquivos recebidos (pasta 0700, arquivos 0600), e um arquivo só recebe seu nome quando chega por completo.
- **Ditado:** pressione a tecla, fale, pressione a tecla de novo – transcrito na máquina com a GPU (whisper.cpp) e inserido onde está o mouse. Se essa máquina falhar, transcreve a sua própria.
- **Modo da borda:** contínuo, ou bloqueado e aberto só com uma tecla de liberação (manter ou alternar). A borda para um vizinho específico pode ter seu próprio modo, inclusive totalmente bloqueada: por exemplo, o notebook de baixo continua contínuo e o da esquerda só é alcançado com a tecla, ou não é alcançado. Uma borda bloqueada vale só para o caminho daqui: um vizinho ainda pode vir para cá, e o caminho de volta para a máquina que está controlando esta continua aberto enquanto isso. Para recusar um vizinho, `seamwalk refuse` na máquina controlada encerra a visita na hora e não deixa esse vizinho entrar por um tempo (5 minutos, se `--minutes` não disser outra coisa); ligado a uma tecla, é o freio de emergência do lado que recebe.
- **Interface:** `seamwalk gui` abre uma janela com um mapa (a rede inteira; arraste qualquer máquina para qualquer casa para ajustar as bordas), pareamento com código, envio de arquivos, configurações e verificações; `seamwalk tray` coloca um ícone na barra.
- **Exibição de estado:** `seamwalk status`, um módulo do Waybar, notificações.
- **Bloqueio compartilhado:** se você bloquear a máquina do posto, as outras também são bloqueadas (`seamwalk lock`, p. ex. a partir do hypridle).

Execução: `go build -o seamwalk ./cmd/seamwalk && ./seamwalk demo`

Verificado: 2026-12-21 – `./check.sh`

## Experimentar sem uma segunda máquina

```
./seamwalk demo
```

Inicia dois nós seamwalk neste dispositivo, pareia-os com um código e percorre tudo uma vez: área de transferência de ida e volta, uma imagem, um arquivo com soma de verificação, ditado pela outra máquina, o mouse atravessa a borda e volta, e um estranho é recusado. O mouse, o teclado, o microfone e a área de transferência desta máquina permanecem intactos; cada etapa mostra o seu tempo.

## Instalação

Requisitos: Linux com Wayland (Hyprland, Sway, KDE Plasma, GNOME; ver "Limites") ou X11, Go ≥ 1.27.5 para compilar. Sob Wayland, o seamwalk passa e recebe o mouse: no Hyprland e no Sway com os protocolos wlroots, no KDE Plasma (a partir do 6.7) e no GNOME (a partir do 51) pelos portais do desktop, depois que você permitir isso lá. Conforme o desktop: `wl-clipboard` e `wtype` (wlroots/Hyprland), `ydotool` (KDE/GNOME), `xclip` e `xdotool` (X11); no KDE/GNOME também um `ydotoold` em execução; `pipewire` para a gravação, `avahi` para encontrar máquinas na rede doméstica, `whisper.cpp` para o ditado, `xkbcli` (libxkbcommon) para adotar o layout de teclado de uma máquina visitante.

Arch: `makepkg -si` no repositório compila e instala o pacote, incluindo a unidade de usuário do systemd `seamwalk.service`.

Sem o pacote do Arch (Debian, Fedora, openSUSE, Arch sem makepkg): compile o seamwalk com `go build ./cmd/seamwalk`, copie-o para `~/.local/bin` e depois execute `seamwalk setup --service` – ele grava a unidade de usuário `seamwalk.service` em `~/.config/systemd/user/`.

No Sway e no Hyprland sem uwsm, o `graphical-session.target` não inicia; ali os serviços só rodam após o login se a sessão os iniciar, e só enxergam as variáveis da sessão (`WAYLAND_DISPLAY`, `HYPRLAND_INSTANCE_SIGNATURE`) depois de `import-environment`. Uma linha na configuração da sessão resolve os dois (`exec` em vez de `exec-once` no Sway):

```
exec-once = systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk
```

`seamwalk setup` e `seamwalk check` avisam quando isso for necessário.

Em cada máquina:

```
systemctl --user enable --now seamwalk
seamwalk setup        # proposta de firewall, atalhos de teclado; KDE e GNOME: permissão para o mouse
```

No KDE e no GNOME é o próprio desktop que pergunta, com dois diálogos, se o seamwalk pode compartilhar o mouse e o teclado. O seamwalk só o deixa perguntar depois que você concordou: no `seamwalk setup` (só este passo: `seamwalk setup --mouse`) ou com o botão na página de visão geral. Os dois dizem antes o que clicar. No KDE marque "Allow the application to do this without asking next time" nos dois diálogos (é assim que a caixa se chama no Plasma em inglês); no segundo a caixa está vazia no início. No GNOME ligue o interruptor nos dois. Se você recusar, a área de transferência, os arquivos e o ditado funcionam sem o mouse, e o seamwalk não pergunta de novo por conta própria. `seamwalk check`, `seamwalk status` e o mapa dizem por que o mouse não pode atravessar em algum lugar.

Parear – na máquina A:

```
seamwalk pair
```

A mostra um código em dígitos grandes e o seu endereço. Na máquina B:

```
seamwalk pair 192.0.2.10        # ou o nome, se o mDNS o encontrar (seamwalk find)
  Where does the other machine (192.0.2.10) stand as seen from here? [left/right/top/bottom] (right)     # proposta: primeiro lado livre
  Code from 192.0.2.10: 481207
```

Depois disso, ambas se conhecem de forma permanente e ambas mostram o mapa. Nada é salvo até que os dois lados concordem; se um recusar, nenhum guarda nada, e o código continua válido. Uma máquina com o mesmo nome que a sua é recusada (então altere `name` no config.json), e também uma máquina nova sob um nome que já está pareado. Se for a mesma máquina, apenas reinstalada, use `seamwalk pair --replace` no lado com a entrada antiga. O código vale por dois minutos, uma única vez, e fica bloqueado após três entradas erradas ou seis recusas. O código é digitado na pergunta ou dado pela entrada padrão (`echo CODE | seamwalk pair ADDRESS`), nunca na linha de comando, que qualquer conta da máquina consegue ler. Se o endereço de um vizinho mudar (novo IP do roteador, outra porta), o serviço o aprende do próximo ping desse vizinho. Se as duas máquinas receberam endereços novos, o serviço procura o vizinho pelo nome na rede (mDNS ou Tailscale) após três pings perdidos e só guarda um endereço que responde com a impressão digital do certificado salva. Se já houver uma máquina no lado escolhido, o lado que já tem um vizinho ali recusa o pareamento e indica o `--side` correspondente (só pode haver uma máquina em cada borda); o código continua válido.

`seamwalk check` verifica tudo: protocolos Wayland para o mouse, ferramentas do desktop, ditado, serviço e cada vizinho com o seu tempo de resposta.

## Atualizar a partir da 0.6

A versão 0.7.0 fala inglês em todo lugar: comandos, mensagens, interface, configurações e o protocolo entre as máquinas.

- **Configurações:** o primeiro comando do seamwalk depois da atualização reescreve uma vez `config.json` e `peers.json` da 0.6 no formato novo, guarda cada original ao lado como `*.v0.6` (um arquivo com link simbólico é reescrito no destino e continua sendo um link) e renomeia `karte.json` para `map.json`; ele avisa isso em duas linhas. Os pareamentos continuam válidos. O serviço apaga na primeira inicialização as pastas de cache antigas de gravações e envios.
- **Reinicie o serviço uma vez:** `systemctl --user restart seamwalk seamwalk-tray`. Enquanto um serviço da 0.6 ainda estiver rodando, os comandos se recusam a migrar e avisam, porque esse serviço voltaria a gravar o formato antigo.
- **Atualize todas as máquinas:** máquinas com 0.6 e com 0.7 não conseguem trabalhar juntas – nem mouse, nem área de transferência, nem arquivos, nem pareamento. Uma máquina com 0.7 aponta um vizinho com 0.6 ou anterior como "runs seamwalk 0.6 or older – update it" (em `neighbors`, `check` e na interface), e uma máquina com 0.6 também recebe uma mensagem para atualizar; só quando uma máquina com 0.6 entra numa 0.7 que está esperando ela culpa uma porta errada ou a versão 0.5, e a causa real é a versão.
- **Unidades:** execute `seamwalk setup --service` de novo para que as unidades instaladas chamem `seamwalk daemon` (o pacote do Arch traz as unidades novas); o `seamwalk check` aponta uma unidade que ainda chama o nome antigo.
- **Os nomes antigos de comandos** (`koppeln`, `dienst`, `kante wechseln`, `--seite` …) continuam funcionando na 0.7.x com um aviso no stderr e deixam de existir na 0.8.0. Atualize atalhos de teclado, o `lock_cmd` do hypridle e scripts para os nomes novos (ver "Comandos"). <!-- german-ok: old 0.6 names -->
- **Scripts que leem `status --json`:** todas as chaves e valores agora estão em inglês (`machine`, `active`, `mic`, `edge`, `neighbors`, `mesh` …; valores como `seamless`, `locked`, `left`). Compare os campos que seu script lê com `seamwalk status --json`.
- **Waybar:** o módulo agora executa `seamwalk status --follow --waybar`, os cliques executam `seamwalk edge switch` e `seamwalk dictation toggle`, e as classes CSS (e as chaves de `format-icons`) mudaram: `hier` → `here`, `dort` → `there`, `gesperrt` → `locked`, `diktat` → `dictation`, `aus` → `off`, `fehler` → `error`. Copie de novo `contrib/waybar/config.jsonc` e `style.css`. <!-- german-ok: old 0.6 names -->

## Interface

```
seamwalk gui        # abrir uma janela (Chrome, Chromium, Brave …; senão o navegador padrão)
seamwalk tray       # ícone na área do sistema da barra; um clique abre a janela
```

- **Visão geral** ("Overview"): um mapa da rede inteira: aparece cada máquina que um vizinho pareado conhece, também as que não estão pareadas com esta (as máquinas repassam suas bordas no ping). Qualquer máquina pode ser arrastada para qualquer casa ou movida com as setas. Máquinas que se tocam no mapa ganham uma borda aberta nesse lado; pareadas que não se tocam ficam afastadas ("Away": pareadas, borda fechada); entre máquinas não pareadas nunca há borda (um botão de corrente na emenda explica como pareá-las). Uma mudança entre duas outras máquinas viaja como ordem por máquinas pareadas (no máximo seis saltos) até uma delas; uma máquina com "Arranging from other maps" desligado a recusa. Ao soltar, a nova borda acende na hora, e "Undo" desfaz o movimento. Um movimento muda só as bordas das máquinas que ele moveu; o que já não cabia no mapa fica como está até "Apply as shown" aplicar o mapa inteiro. "Away" também deixa de fora um vizinho com um seamwalk antigo que não o conhece; `neighbors`, `check` e `status` o mostram como "away". O botão "•••" no cartão de cada outra máquina (ou um clique no cartão, Enter no teclado) abre suas ações; para um vizinho: o modo dessa borda (como todas as bordas, contínua, só com tecla, bloqueada), movê-lo, em canto, desparear; uma borda bloqueada mostra um cadeado na emenda, e a emenda para um vizinho offline fica esmaecida. Abaixo do mapa: avisos, uma linha por vizinho offline com o motivo quando os cartões são estreitos demais para mostrá-lo, um recolhível "What do these mean?" com a legenda e as palavras "Key only", "Seat machine" e "visit", o freio de emergência e o contador da área de transferência. Ao lado: modo da borda com a liberação, ditado e bloqueio; embaixo, o histórico ("Mouse is on …"). Decisão `docs/decisions/2026-12-20-network-map.md`.
- **Parear:** "Show code" (dígitos grandes, endereço, validade restante, tentativas falhas) ou "Join" com endereço e código; as máquinas encontradas na rede aparecem no topo de "Join", e um clique preenche o endereço.
- **Arquivos:** arraste arquivos para dentro ou selecione-os, escolha o destino ("Automatic": onde o mouse esteve por último); abaixo, os arquivos recebidos, com "Open folder".
- **Configurações:** todos os campos do config.json com uma explicação, exceto o modo da borda, que a visão geral troca na hora; valores que quebrariam uma função sem aviso (um limite de cópia abaixo de 1 MB, um idioma sem sentido) são recusados ao salvar; um reinício do serviço (botão no banner) os aplica. "Arranging from other maps" (ligado por padrão) decide se outras máquinas podem mudar as bordas desta pelo mapa delas.
- **Verificação:** as mesmas linhas de `seamwalk check`; uma correção fica em uma linha própria abaixo do achado, e os limites ficam recolhidos no fim.

O servidor escuta apenas em `127.0.0.1` (porta aleatória) e está dentro do binário; não há nada a instalar. O `seamwalk gui` busca com a chave de acesso um tíquete de uso único (válido por dois minutos) e entrega ao navegador apenas uma página inicial na sua própria pasta de execução, que só você pode ler, então nem a chave nem o tíquete aparecem na linha de comando do navegador; a página troca o tíquete por uma chave de sessão que guarda na sua aba e envia como cabeçalho em cada requisição (sem cookie, então outro servidor em 127.0.0.1 nunca a vê). Também são necessários o cabeçalho Host correto e, para alterações, o cabeçalho `X-Seamwalk`; páginas web estranhas no mesmo navegador não conseguem chegar até ele assim. Uma segunda chamada de `seamwalk gui` apenas abre outra janela no servidor em execução, e só depois que esse servidor provar que conhece a chave de acesso (a própria chave nunca sai do comando); se a prova faltar, por exemplo porque uma execução que travou deixou o endereço para trás, um novo servidor é iniciado; o servidor se encerra sozinho quando a janela é fechada (`--stay` o mantém, `--no-window` apenas mostra o endereço). `seamwalk setup --service` grava, ao lado da unidade do serviço, também `seamwalk-tray.service`, o atalho `~/.local/share/applications/seamwalk.desktop` e o ícone (`~/.local/share/icons/hicolor/scalable/apps/seamwalk.svg`); o pacote traz os dois em `/usr/share`. O ícone na área do sistema precisa de uma barra com área do sistema (Omarchy: widget `omarchy.tray`, Waybar: módulo `tray`).

## Comandos

`seamwalk COMANDO --help` diz o que um comando faz e lista suas opções.

| Comando | Efeito |
|---|---|
| `pair [ADDRESS] [--side S] [--replace]` | sem endereço: mostrar um código e aguardar · com endereço: parear ali · `--replace`: substituir a entrada antiga com o mesmo nome |
| `neighbors` | máquinas pareadas, alcançáveis, tempo de resposta |
| `arrange [NAME SIDE] [--there SIDE]` | mostrar o mapa · alterar um lado; `--there` define a borda de lá para uma passagem em canto (precisa do serviço nos dois lados) (o lado oposto se ajusta sozinho; um lado ocupado é recusado; se o outro estava desligado, ele assume a configuração mais nova sozinho no próximo ping) |
| `unpair NAME` | esquecer uma máquina; o vizinho é avisado e também nos esquece. Se o serviço em execução não receber o aviso, o comando falha e o serviço se atualiza em até 15 s |
| `find` | procurar máquinas seamwalk na rede |
| `status [--follow] [--json\|--waybar]` | quem tem o mouse, borda, microfone, ditado · `--follow --json` imprime uma linha JSON por alteração |
| `send FILE… [--to NAME]` | arquivos para onde está o mouse, ou para onde ele esteve por último |
| `dictation toggle` | gravação ligada · desligada, transcrever, inserir |
| `edge seamless\|hold\|toggle` | modo da borda (fica salvo) |
| `edge press\|release\|switch` | tecla de liberação |
| `edge seamless\|hold\|toggle\|locked\|default --neighbor NAME` | modo próprio só para o caminho daqui até NAME (`default`: de novo como todas as bordas); fica salvo em `peers.json` |
| `lock` | bloquear também as máquinas pareadas (para o `lock_cmd` do hypridle) |
| `refuse [NAME] [--minutes N]` | encerrar a visita de NAME (sem NAME: do vizinho que está controlando esta máquina) e não deixá-lo entrar por N minutos (padrão 5, `0` cancela); o vizinho fecha a sua borda para cá; vale até o serviço reiniciar |
| `gui [--no-window] [--stay]` | interface gráfica (janela); `--no-window` apenas mostra o endereço |
| `tray` | ícone na área do sistema: estado do mouse, menu (ditado, bloquear vizinhos, iniciar o serviço, fechar o ícone), clique abre a interface |
| `setup [--service]` | proposta de firewall, unidades do systemd (serviço e ícone), atalhos de teclado |
| `check` | verificação geral, com os limites |
| `demo [--keep]` | dois nós neste dispositivo, tudo uma vez |
| `daemon` | serviço em primeiro plano (senão, via systemd) |

## Configurações

`~/.config/seamwalk/config.json` (criado na primeira chamada):

| Campo | Padrão | Significado |
|---|---|---|
| `name` | nome do host | nome desta máquina (a–z, 0–9, hífen); um arquivo sem `name` recebe o nome do host |
| `port`, `pair_port` | 4243, 4244 | canal próprio (tcp, também para o mouse), pareamento (tcp) |
| `brake_key` | 119 (Pause) | código evdev da tecla que devolve o mouse na hora ao repassá-lo; a própria tecla não é repassada. O código de uma tecla é mostrado por `sudo evtest` ou `wev`; `0` a desliga |
| `brake_esc` | `true` | três Esc em um segundo também devolvem o mouse (para teclados sem Pause); quem aperta Esc várias vezes seguidas define `false`. Se os dois freios de emergência estiverem desligados, o `seamwalk check` avisa |
| `network` | `lan` | `lan` (mDNS) ou `tailscale` (máquinas da tailnet; escuta só ali) |
| `announce` | `true` | visível via mDNS |
| `seat` | `false` | aqui é onde a pessoa se senta: o mouse começa aqui, e vizinhos com `dictation.mic` = `seat` gravam aqui enquanto você os controla daqui (os vizinhos ficam sabendo de uma mudança no próximo ping) |
| `edge` | `seamless` | `seamless`, `hold`, `toggle` |
| `arrange_locked` | `false` | `true`: os mapas de outras máquinas não podem reorganizar esta máquina (ordens e reorganizações vindas de um mapa são recusadas, também quando chegam depois pelo ajuste de lados porque esta máquina estava desligada); o próprio mapa e `seamwalk arrange` continuam funcionando. Na interface: Configurações, "Arranging from other maps" |
| `clipboard`, `clipboard_max_bytes` | `true`, 20 MB | área de transferência compartilhada ligada/desligada, limite |
| `dictation.server` | vazio | máquina que transcreve; vazio = esta |
| `dictation.backend`, `dictation.model`, `dictation.language` | `whisper`, –, `auto` | `whisper` (whisper.cpp, modelo `ggml-*.bin`), `superwhisper`, `fake`; idioma `auto` ou um código como `pt` |
| `dictation.mic` | `target` | `target` (onde está o mouse), `seat` (a máquina do posto, se ela estiver controlando esta máquina agora; senão, aqui) ou um nome de máquina |
| `dictation.lend_mic` | `seat` | quem pode gravar com o microfone desta máquina: `seat` (só se ela for a máquina do posto), `all` (qualquer vizinho pareado), `off` (ninguém); cada gravação para um vizinho mostra uma notificação |
| `shared_lock` | `true` | se um vizinho bloquear com `seamwalk lock`, esta máquina também é bloqueada (`loginctl lock-session`) |
| `desktop` | detectado | `hyprland`, `wlroots`, `kde`, `gnome`, `x11`, `fake` (modo de teste; a interface só o oferece quando já está ajustado) |
| `downloads` | `~/Downloads/seamwalk` | pasta de destino dos arquivos recebidos; o seamwalk a cria com 0700, uma pasta que você configurar mantém suas permissões |

## Teclas

O seamwalk não vincula teclas sozinho; `seamwalk setup` mostra as linhas. Para o Hyprland:

```
bind  = SUPER, F12, exec, seamwalk dictation toggle
bind  = , Scroll_Lock, exec, seamwalk edge switch     # alternar a liberação
# ou manter em vez disso:
# bind  = , Scroll_Lock, exec, seamwalk edge press
# bindr = , Scroll_Lock, exec, seamwalk edge release
```

A tecla da borda só age na máquina onde está vinculada: na máquina do posto (onde a pessoa se senta) ela alterna a borda dessa máquina; enquanto o mouse está lá, ela age na outra máquina e alterna o bloqueio dela, se também estiver vinculada ali. Lá a borda fica aberta no modo `toggle` até que você volte para a máquina do posto.

Bloqueio compartilhado com o hypridle (`~/.config/hypr/hypridle.conf`):

```
general {
    lock_cmd = seamwalk lock; pidof hyprlock || hyprlock
}
```

A tecla do ditado precisa estar em toda máquina: o seamwalk leva o toque da tecla até onde está o mouse, e o ditado começa ali.

## Waybar

`contrib/waybar/config.jsonc` e `style.css` (no pacote, em `/usr/share/seamwalk/waybar/`): mostram quem tem o mouse – ◆ aqui, ◇ lá, ▣ bloqueado, ● ditado em execução; `error` em vermelho se o config.json estiver quebrado, com o motivo na dica de balão. Um clique alterna a borda, um clique com o botão direito inicia o ditado.

## Segurança

- Pareamento com CPace (PAKE, draft-irtf-cfrg-cpace-21 sobre ristretto255, implementação própria em `internal/cpace`, verificada com os vetores de teste do rascunho; máquinas com 0.6.0 ou anterior precisam ser atualizadas antes, a outra máquina as aponta): quem não conhece o código recebe uma chave diferente; quem escuta não consegue adivinhar o código depois. A máquina que entra prova a chave primeiro; só então responde a que estava esperando. Além disso, as duas provam que possuem a chave da impressão digital que enviam, então quem conhece o código não consegue registrar a impressão digital de outra máquina; uma máquina com 0.3.3 ou anterior é recusada com o aviso de atualizar as duas. Conexões que não adivinham nenhum código (mudas, lixo) não custam tentativa nem seguram ninguém.
- Depois disso, apenas TLS 1.3 com verificação mútua das impressões digitais dos certificados. Uma máquina não pareada falha no handshake e não recebe nenhum byte de dados de aplicação; `seamwalk unpair` bloqueia imediatamente: conexões em espera, transferências ainda chegando, uma visita em andamento e uma gravação para essa máquina terminam na hora, e uma área de transferência ou um arquivo que já estava completo não é mais aplicado.
- Cada máquina pareada pode manter no máximo 16 conexões ao mesmo tempo, e uma transferência que não avança por 30 s termina. Um estranho com muitos endereços (IPv6 contado por /64) não consegue bloquear as máquinas pareadas no endereço conhecido delas; uma máquina pareada cujo endereço acabou de mudar conta como estranha até que seu primeiro ping chegue, então um estranho no mesmo /64 de IPv6 pode mantê-la fora enquanto continuar insistindo.
- Uma máquina pareada também não consegue inundar esta: ela dispara no máximo um bloqueio a cada 3 s, dados alterados nos pings dela são salvos no máximo a cada 10 s, muitos arquivos seguidos trazem um aviso e um resumo, e handshakes recusados aparecem no registro no máximo uma vez por minuto por remetente. Ela não consegue levar o contador de "quem está com o mouse" a um fim. Os tickets de sessão estão desativados, então cada conexão verifica a impressão digital de novo.
- Nomes de arquivo perdem qualquer caminho; nada vai parar fora da pasta de destino. Arquivos incompletos são apagados.
- Uma máquina que recebe arquivos reserva espaço para todas as transferências em andamento, assim 1 GiB fica livre mesmo quando vários arquivos chegam ao mesmo tempo; um vizinho envia no máximo quatro arquivos ao mesmo tempo.
- Uma máquina só pode se declarar "ativa" por conta própria.
- Por padrão, vizinhos só podem gravar com o microfone na máquina do posto (`dictation.lend_mic`); as gravações ficam em `~/.cache/seamwalk/recordings` (só você pode ler) e são apagadas depois da transcrição.
- Um vizinho que se diz máquina do posto não ganha nada com isso: não abre nenhuma borda bloqueada nem recebe o microfone; `seamwalk check` avisa quando mais de uma máquina diz ser a do posto.
- Qualquer vizinho pareado pode transcrever na máquina com o backend de ditado; roda uma transcrição por vez, outras duas esperam (uma por vizinho) e qualquer outra é recusada com uma mensagem. Se o vizinho desligar, a transcrição dele para. Se a máquina de transcrição recusar, a alternativa local avisa.
- Pareado significa confiança total: um vizinho pareado pode digitar e clicar na sua máquina (para isso ele abre um fluxo na borda onde está). Pareie apenas máquinas em que você confie até esse ponto.
- O mouse só vai para vizinhos que responderam ao último ping e que conseguem receber o mouse; para uma máquina desligada, a borda continua fechada. Uma visita termina após 2 s sem sinal de vida; se a linha travar com a fila cheia, ela termina na hora, e as teclas mantidas são soltas.
- Área de transferência: cópias que o programa marca como secretas (`x-kde-passwordManagerHint`: KeePassXC, KDE) ficam locais, também quando a marca aparece enquanto o seamwalk lê a cópia. Programas sem essa marca (`pass -c`, `wl-copy`, a maioria das ferramentas de linha de comando) são texto comum para o seamwalk: uma senha copiada assim vai para todas as máquinas e fica no histórico da área de transferência delas. Se não quiser isso, defina `clipboard` como `false`.

## Limites

- Passar e receber o mouse funciona apenas sob Wayland. O X11 precisa de um backend próprio, que ainda falta; essas máquinas participam da área de transferência, dos arquivos e do ditado, mas não do mouse.
- O mouse no KDE e no GNOME é novo e até agora só foi testado em máquinas virtuais (Plasma 6.8, GNOME 51). Versões mais antigas (a partir do Plasma 6.1 e do GNOME 46) podem funcionar, mas perguntam a cada login. Um visitante digita com o layout de teclado da máquina com KDE ou GNOME, uma janela não pode ser arrastada pela borda, e uma máquina bloqueada não aceita visitas. O KDE mostra a mensagem "Input Capture Started" sempre que o mouse sai; o botão de configurações dela a desativa. O GNOME mostra seu sinal laranja de compartilhamento enquanto o seamwalk pode compartilhar o mouse; um clique nele pode desativar isso.
- Vários monitores: cada borda fica no monitor mais externo do seu lado (posição via xdg-output); a entrada acontece na borda desse monitor. Quando um monitor é desconectado ou conectado, as faixas acompanham. Testado em desktops Sway invisíveis com monitores deslocados e escala, ainda não numa configuração real de vários monitores. Se o compositor não oferecer xdg-output, o `seamwalk check` avisa.
- A faixa da borda tem 8 pixels de largura e é invisível: nas bordas com vizinho, não se chega a barras de rolagem, cantos quentes nem à borda mais externa de uma barra. Onde você precisa de algo ali, bloqueie a borda (`edge hold` ou `toggle`), bloqueie só a borda para esse vizinho (`edge locked --neighbor NAME`) ou deixe esse lado sem vizinho.
- Tela de bloqueio: se a máquina que envia bloquear durante uma visita, a visita termina e o mouse volta para casa. Se a que recebe bloquear, o seu teclado digita no campo de senha dela; o caminho de volta pela borda reaparece depois de desbloquear, e o freio de emergência funciona a qualquer momento.
- Layout de teclado: a máquina que envia manda o seu layout no início da visita; a receptora o usa durante essa visita e depois volta ao próprio. A receptora aceita um layout por visita, só logo no início e só depois que o `xkbcli` (libxkbcommon) o compilou como teste; um layout que não compila ou que carrega arquivos (`include`) é recusado, e a visita digita com o layout da própria receptora. Sem `xkbcli`, a receptora fica sempre com o dela; `seamwalk check` avisa.
- A repetição de teclas acontece na máquina receptora, no ritmo dela. Se a rede travar por mais tempo que o atraso de repetição (normalmente 0,6 s) enquanto uma tecla estiver pressionada, o caractere se repete lá até chegar a soltura.
- No máximo quatro vizinhos por máquina, um por borda; para um quinto, primeiro desemparelhe um.
- No Wayland não dá para arrastar arquivos através da borda – para arquivos, use `seamwalk send`.
- KDE e GNOME: lá o ditado digita com `ydotool type`, que envia os caracteres como códigos de tecla dos EUA – num layout alemão, y e z podem estar trocados. O `ydotool` não consegue digitar caracteres fora do ASCII (letras acentuadas, tremas): esse texto não é digitado, mas vai para a área de transferência, e uma notificação diz para colá-lo com Ctrl+V. Sob Hyprland, Sway e X11, digitam `wtype` ou `xdotool`, respectivamente.
- GNOME: a área de transferência compartilhada precisa do protocolo Wayland data-control, que o GNOME não oferece; o `seamwalk check` tenta e informa isso. KDE e GNOME não foram testados em hardware real.
- Interface: a página foi verificada no Chrome e no Chromium sem cabeça, com sequências de cliques (parear, arrastar pelo caminho de arrastar do navegador, arquivos de até 1,5 GiB, configurações, ditado) contra dois serviços reais; o `seamwalk gui` abre uma janela de aplicativo. O Firefox não foi verificado. O ícone na área do sistema se registra na barra do Omarchy e é consultado por ela; a imagem e o clique no menu numa barra real ainda não foram vistos. O GNOME mostra esses ícones só com uma extensão. Sem um navegador Chromium, o navegador padrão abre a página como uma aba comum.
- Falta um pacote para o AUR: o `PKGBUILD` compila a partir do repositório baixado.
- Tudo foi testado com simulações (desktop falso, entrada falsa, ditado falso) e com dois serviços reais numa mesma máquina; o acesso ao Wayland tem um teste ao vivo (`SEAMWALK_LIVE=1 go test ./internal/input/wayland/`, move o ponteiro real). Uma execução do serviço pronto em duas máquinas Hyprland reais foi confirmada manualmente (`docs/reports/2026-12-08-first-real-run.md`); o `tests/headless.sh` roda o código de entrada real entre dois desktops Sway invisíveis (layouts, repetição, tela de bloqueio, monitores). Ainda não confirmados em hardware real estão os atalhos de teclado (SUPER+…) durante uma visita (o inibidor está embutido; falta saber se o Hyprland o respeita para a faixa), vários monitores, AltGr com outro layout, reinício do receptor no meio de uma visita e a tela de bloqueio. O firewall precisa liberar a porta do canal (4243/tcp) e a porta de pareamento (4244/tcp).
- Máquinas com 0.6 e com 0.7 não conseguem trabalhar juntas; atualize todas as máquinas (ver "Atualizar a partir da 0.6").

## Desenvolvimento

```
./check.sh          # gofmt, vet, testes com o detector de corridas, verificação de inglês, build, demo, dois serviços reais, headless, PKGBUILD
tests/headless.sh   # só o teste de Wayland: dois Sway invisíveis (precisa de sway e xkbcli), cerca de 1,5 minuto
tests/headless-portal.sh   # só KDE e GNOME pelos seus portais, em contêineres (precisa de podman; cria uma vez uma imagem de 3 GB), cerca de 1 minuto
```

Sem `sway` e `xkbcli`, `./check.sh` avisa que pula o teste de Wayland. Sem podman, ou antes de criar a imagem, ele pula o teste com KDE e GNOME. A máquina da CI não tem nada disso, então a CI não verifica nem o backend de Wayland nem o KDE e o GNOME; rode `tests/headless.sh` e `NEWEST=1 tests/headless-portal.sh` (KDE e GNOME de hoje) localmente antes de um release. Os números de versão são escritos pelo release-please em `cmd/seamwalk/main.go` e `PKGBUILD` (marca `x-release-please-version`, configurações em `release-please-config.json`).

As propriedades que nunca podem quebrar estão em `verify/ledger.tsv` (pareamento, canal, borda, visita, formato de quadro, área de transferência, armazenamento de arquivos, proteção de acesso da interface, menu da bandeja, sistema inteiro); as verificações são os arquivos `props_test.go`, exaustivas sobre modelos pequenos ou por amostragem. `verify/red/` mostra, para cada propriedade, uma falha implantada na qual a verificação falha.

Estrutura: `cmd/seamwalk` (comandos), `internal/pairing` (código), `internal/cpace` (CPace), `internal/channel` (canal mTLS), `internal/trust` (lista de confiança), `internal/input` (interface de entrada, falsa) com `internal/input/wayland` (backend Wayland), `internal/input/ei` (protocolo de entrada do KDE e do GNOME) e `internal/input/portal` (permissão, sessões, recepção e envio de uma visita nesses desktops), `internal/wire` (formato de quadro do fluxo de entrada), `internal/visit` (visita: quem tem o mouse), `internal/node` (serviço), `internal/mesh` (mapa da rede), `internal/desktop` (adaptador por desktop), `internal/clip`, `internal/dictation`, `internal/edge`, `internal/discovery`, `internal/ctl` (socket de controle), `internal/demo` (demonstração = teste ponta a ponta), `internal/ui` (aparência no terminal), `internal/gui` (servidor web e página da interface, dentro do binário), `internal/tray` (ícone na área do sistema via D-Bus), `internal/legacy` (atualização única das configurações da 0.6). Regras para agentes: `AGENTS.md`.

Contribuir: `CONTRIBUTING.md` (mensagens de commit seguem o Conventional Commits; `./check.sh` precisa estar verde). Falhas de segurança devem ser reportadas em privado, veja `SECURITY.md`. A CI (`.github/workflows/ci.yml`) executa `./check.sh`, `security.yml` verifica com gitleaks, zizmor e OpenSSF Scorecard, `release.yml` cria versões com o release-please.

Licença: GPL-3.0-only.

## Status

Status: 2026-12-28 · ativo, público desde 2026-12-08, versão atual v0.7.0 (mudança incompatível: inglês em todo lugar, ver "Atualizar a partir da 0.6"; decisão `docs/decisions/2026-12-21-english-only.md`); núcleo de entrada próprio pronto, testes manuais em hardware real pendentes
- **Reformulação (desde 2026-12-08):** o seamwalk captura e reproduz mouse e teclado por conta própria, sem o lan-mouse
  (decisão `docs/decisions/2026-12-08-own-input-core.md`, plano `docs/plans/2026-12-08-own-core.md`).
  Pronto: backend Wayland, formato de quadro, fluxo pelo canal protegido, controle de visita com freio de emergência e faixa de borda, lan-mouse removido, o passo 4 (o layout de teclado vai junto, vários monitores com conexão e desconexão, tela de bloqueio, retomar o bloqueio do ponteiro; relatório `docs/reports/2026-12-09-spike-leftovers.md`). Em aberto: confirmar o passo 4 em hardware real (ver "Limites").
- Nova construção com o processo 100x (código novo); o estado anterior com o lan-mouse está superado.
- Publicado em 2026-12-08 como v0.1.0: CI, verificações de segurança, arquivos da comunidade, histórico recomeçado. O histórico anterior (com registros de sessão) fica guardado em privado em `lippistudio/seamwalk-historie`.
- Pronto: pareamento, canal próprio, mouse e teclado pela borda (núcleo próprio), disposição, área de transferência, arquivos, ditado com alternativa, status e Waybar, localização via mDNS/Tailscale, pacote e unidade do systemd, interface gráfica (`seamwalk gui`, desde 2026-12-20 com um mapa da rede inteira) e ícone na área do sistema (`seamwalk tray`; decisão `docs/decisions/2026-12-08-gui.md`).
- 0.7.0 (lançada em 2026-12-28): tudo em inglês – código, comandos, interface, configurações, protocolo e documentação; as configurações da 0.6 são atualizadas uma vez, os nomes antigos de comandos funcionam até a 0.8.0. Os originais em alemão de planos, decisões e relatórios ficam como arquivo em `docs/plaene/`, `docs/entscheidungen/` e `docs/berichte/`.
- Em aberto: testes manuais em hardware real (atalhos de teclado, vários monitores, AltGr, tela de bloqueio); KDE e GNOME em hardware real; um backend para X11; teste da área de transferência no KDE/GNOME.
- Não construído (pedidos extras): `seamwalk jump` (levar o ponteiro a uma máquina por tecla) e um plugin próprio para a barra do Omarchy; o módulo do Waybar cobre a exibição.
- Verificado: doze rodadas de revisão antes da reformulação (com lan-mouse) e as rodadas de revisão depois dela (2026-12-09/10: código, comportamento, interface, teste de lançamento; a sétima rodada respondeu "pronto para lançar"); 55 propriedades no ledger, todas se mantêm e foram verificadas com mutações (46 delas de novo em 2026-12-21, as nove para KDE e GNOME em 2026-12-28); relatório `docs/reports/2026-12-07-verification.md`. Mapa do projeto: `floorplan/index.html`.
- Revisão de segurança 2026-12-09 (relatório `docs/reports/2026-12-09-security-review.md`): desparear encerra na hora conexões retidas, visitas e gravações; a lista de confiança é gravada sob um bloqueio de arquivo; por padrão só a máquina do posto empresta o microfone; a chave da interface não aparece mais na linha de comando do navegador. Desde então a interface usa um tíquete de uso único e um cabeçalho de sessão em vez de um cookie, textos alheios são limpos de caracteres de controle antes de chegar ao terminal ou a uma notificação, a requisição remota de colar foi removida e o canal limita conexões abertas, tamanho de arquivos e espaço em disco (relatório `docs/reports/2026-12-09-open-items.md`).
- Ditados terminam sozinhos após dez minutos (com aviso); o próximo toque transcreve o que foi gravado até então.
- Em aberto: `offen liste --projekt seamwalk`; todos os testes manuais em hardware real estão reunidos em um ponto (O743).
