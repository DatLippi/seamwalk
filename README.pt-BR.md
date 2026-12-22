<!-- translated-from: README.md sha256:214f9313d2a0 -->
<img src="internal/gui/web/icon.svg" alt="" width="72" height="72">

# seamwalk

<!-- languages:start -->
[English](README.md) · [Deutsch](README.de.md) · [Español](README.es.md) · **Português (BR)**
<!-- languages:end -->

<p align="center">
  <a href="docs/media/seamwalk-film.mp4"><img src="docs/media/seamwalk-film.gif" alt="seamwalk: um mouse e um teclado controlam um notebook de 13″, um desktop e um notebook de 17″; digitação, copiar e colar e arquivos atravessam as costuras; depois a janela do seamwalk com o mapa da rede, o código de pareamento e os arquivos recebidos" width="800"></a><br>
  <sub>Música gerada com Google Flow Music (Lyria 4)</sub>
</p>

Mouse, teclado, área de transferência, arquivos e ditado entre várias máquinas Linux – configurado com um código de 6 dígitos, tão fácil quanto „Mouse without Borders“.

O programa em si (comandos, mensagens, interface) está em alemão.

> **Estado dos testes:** Em duas máquinas reais com Hyprland, cada uma com um monitor, foram confirmados a passagem de ida e volta, o freio de emergência (pausa e Esc três vezes), digitar, rolar, clicar, arrastar, a área de transferência e os arquivos
> (`docs/berichte/2026-12-08-echtlauf-erster-test.md`, a mais recente com o estado após a rodada 2 de revisão). **Testado em dois desktops Sway invisíveis (`tests/kopflos.sh`), ainda não em hardware real:** o layout de teclado que viaja junto (AltGr, Shift, Z/Y), a repetição de teclas, Esc após cliques e rolagem, ir e voltar várias vezes, a tela de bloqueio dos dois lados, vários monitores inclusive desconectar e reconectar, a passagem em diagonal (sai pela esquerda, entra por baixo). **Testado apenas contra simulações:** a supressão de atalhos de teclado durante uma visita, um tempo limite mais curto após uma queda do Wi-Fi. Ainda faltam KDE, GNOME e X11 (ver „Limites“).

```
  ┌───────────┐    ┌───────────────┐    ┌─────────┐
  │ rechner-b │ ◀▶ │ ▸ rechner-a ◂ │ ◀▶ │ laptop  │
  └───────────┘    └───────────────┘    └─────────┘
```

- **O mouse atravessa a borda, o teclado acompanha.** O seamwalk faz isso sozinho, sem programa extra: uma faixa estreita na borda da tela captura o ponteiro, e o fluxo passa pelo mesmo canal protegido de tudo o mais (Wayland: Hyprland e Sway; outros desktops wlroots não foram testados). O seu layout de teclado vai junto: a outra máquina digita exatamente como o seu próprio teclado, mesmo que o layout dela seja outro (AltGr, Z/Y, Shift+2). O freio de emergência devolve o mouse na hora: pausa ou Esc três vezes em menos de um segundo (ambos configuráveis).
- **Disposição:** `seamwalk anordnen laptop rechts` – a outra máquina assume o lado oposto sozinha. Em canto também funciona: `seamwalk anordnen laptop links --drueben unten` (aqui à esquerda, lá a borda de baixo), se as duas tiverem a versão 0.3.0 ou mais nova. Uma máquina por borda: o pareamento e o `anordnen` recusam um lado ocupado, e o `seamwalk pruefen` aponta dois vizinhos na mesma borda que sobraram de uma versão antiga.
- **Área de transferência:** Ctrl+C aqui, Ctrl+V ali; texto e imagens (um formato por cópia: texto, se for oferecido, senão a imagem – uma célula de tabela chega como texto), até 20 MB, sem eco. Listas de arquivos (arquivos copiados) não são enviadas nem aceitas.
  Arquivos copiados no gerenciador de arquivos não viajam – para eles existe `seamwalk senden`.
- **Arquivos:** `seamwalk senden urlaub.jpg` vai para `~/Downloads/seamwalk/` da máquina onde está o mouse – ou onde ele estava há pouco, na última que ele visitou; com `--an NOME` você mesmo indica o destino. Só você pode ler os arquivos recebidos (pasta 0700, arquivos 0600), e um arquivo só recebe seu nome quando chega por completo.
- **Ditado:** pressione a tecla, fale, pressione a tecla de novo – transcrito na máquina com a GPU (whisper.cpp) e inserido onde está o mouse. Se essa máquina falhar, transcreve a sua própria.
- **Modo da borda:** contínuo, ou bloqueado e aberto só com uma tecla de liberação (manter ou alternar). Uma transição específica pode ter seu próprio modo, inclusive totalmente bloqueada: por exemplo, o notebook de baixo continua contínuo e o da esquerda só é alcançado com a tecla, ou não é alcançado. Uma transição bloqueada vale só para o caminho daqui: um vizinho ainda pode vir para cá, e o caminho de volta para a máquina que está controlando esta continua aberto enquanto isso. Para recusar um vizinho, `seamwalk abweisen` na máquina controlada encerra a visita na hora e não deixa esse vizinho entrar por um tempo (5 minutos, se `--minuten` não disser outra coisa); ligado a uma tecla, é o freio de emergência do lado que recebe.
- **Interface:** `seamwalk gui` abre uma janela com um mapa (a rede inteira; arraste qualquer máquina para qualquer casa para ajustar as transições), pareamento com código, envio de arquivos, configurações e verificações; `seamwalk tray` coloca um ícone na barra.
- **Exibição de estado:** `seamwalk status`, um módulo do Waybar, notificações.
- **Bloqueio compartilhado:** se você bloquear a máquina de trabalho, as outras também são bloqueadas (`seamwalk sperren`, p. ex. a partir do hypridle).

Execução: `go build -o seamwalk ./cmd/seamwalk && ./seamwalk vorfuehren`

Verificado: 2026-12-20 – `./pruefen.sh`

## Experimentar sem uma segunda máquina

```
./seamwalk vorfuehren
```

Inicia dois nós seamwalk neste dispositivo, pareia-os com um código e percorre tudo uma vez: área de transferência de ida e volta, uma imagem, um arquivo com soma de verificação, ditado pela outra máquina, o mouse atravessa a borda e volta, e um estranho é recusado. O mouse, o teclado, o microfone e a área de transferência desta máquina permanecem intactos; cada etapa mostra o seu tempo.

## Instalação

Requisitos: Linux com Wayland (Hyprland, Sway, KDE; GNOME ver „Limites“) ou X11, Go ≥ 1.27.5 para compilar. Sob Wayland, o seamwalk consegue passar e receber o mouse hoje com os protocolos wlroots (Hyprland, Sway). Conforme o desktop: `wl-clipboard` e `wtype` (wlroots/Hyprland), `ydotool` (KDE/GNOME), `xclip` e `xdotool` (X11); no KDE/GNOME também um `ydotoold` em execução; `pipewire` para a gravação, `avahi` para encontrar máquinas na rede doméstica, `whisper.cpp` para o ditado, `xkbcli` (libxkbcommon) para adotar o layout de teclado de uma máquina visitante.

Arch: `makepkg -si` no repositório compila e instala o pacote, incluindo a unidade de usuário do systemd `seamwalk.service`.

Sem o pacote do Arch (Debian, Fedora, openSUSE, Arch sem makepkg): compile o seamwalk com `go build ./cmd/seamwalk`, copie-o para `~/.local/bin` e depois execute `seamwalk einrichten --dienst` – ele grava a unidade de usuário `seamwalk.service` em `~/.config/systemd/user/`.

No Sway e no Hyprland sem uwsm, o `graphical-session.target` não inicia; ali os serviços só rodam após o login se a sessão os iniciar, e só enxergam as variáveis da sessão (`WAYLAND_DISPLAY`, `HYPRLAND_INSTANCE_SIGNATURE`) depois de `import-environment`. Uma linha na configuração da sessão resolve os dois (`exec` em vez de `exec-once` no Sway):

```
exec-once = systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk
```

`seamwalk einrichten` e `seamwalk pruefen` avisam quando isso for necessário.

Em cada máquina:

```
systemctl --user enable --now seamwalk
seamwalk einrichten        # Firewall-Vorschlag, Tastenbindungen
```

Parear – na máquina A:

```
seamwalk koppeln
```

A mostra um código em dígitos grandes e o seu endereço. Na máquina B:

```
seamwalk koppeln 192.0.2.10        # oder den Namen, wenn mDNS ihn findet (seamwalk finden)
  Wo steht der andere Rechner (192.0.2.10) von hier aus? [links/rechts/oben/unten] (rechts)     # Vorschlag: erste freie Seite
  Code von 192.0.2.10: 481207
```

Depois disso, ambas se conhecem de forma permanente e ambas mostram o mapa. Nada é salvo até que os dois lados concordem; se um recusar, nenhum guarda nada, e o código continua válido. Uma máquina com o mesmo nome que a sua é recusada (então altere `name` no config.json), e também uma máquina nova sob um nome que já está pareado. Se for a mesma máquina, apenas reinstalada, use `seamwalk koppeln --ersetzen` no lado com a entrada antiga. O código vale por dois minutos, uma única vez, e fica bloqueado após três entradas erradas ou seis recusas. O código é digitado na pergunta ou dado pela entrada padrão (`echo CODE | seamwalk koppeln ADRESSE`), nunca na linha de comando, que qualquer conta da máquina consegue ler. Se o endereço de um vizinho mudar (novo IP do roteador, outra porta), o serviço o aprende do próximo ping desse vizinho. Se as duas máquinas receberam endereços novos, o serviço procura o vizinho pelo nome na rede (mDNS ou Tailscale) após três pings perdidos e só guarda um endereço que responde com a impressão digital do certificado salva. Se já houver uma máquina no lado escolhido, o lado que já tem um vizinho ali recusa o pareamento e indica o `--seite` correspondente (só pode haver uma máquina em cada borda); o código continua válido.

`seamwalk pruefen` verifica tudo: protocolos Wayland para o mouse, ferramentas do desktop, ditado, serviço e cada vizinho com o seu tempo de resposta.

## Interface

```
seamwalk gui        # Fenster öffnen (Chrome, Chromium, Brave …; sonst der Standardbrowser)
seamwalk tray       # Symbol im Systemabschnitt der Leiste; Klick öffnet das Fenster
```

- **Visão geral:** um mapa da rede inteira: aparece cada máquina que um vizinho pareado conhece, também as que não estão pareadas com esta (as máquinas repassam suas transições no ping). Qualquer máquina pode ser arrastada para qualquer casa ou movida com as setas. Máquinas que se tocam no mapa ganham uma transição nesse lado; pareadas que não se tocam ficam „abseits“ (pareadas, transição fechada); entre máquinas não pareadas nunca há transição (um botão de corrente na emenda explica como pareá-las). Uma mudança entre duas outras máquinas viaja como ordem por máquinas pareadas (no máximo seis saltos) até uma delas; uma máquina com „Umstellen über andere Karten“ desligado a recusa. Ao soltar, a nova transição acende na hora, e „Rückgängig“ desfaz o movimento. Um movimento muda só as transições das máquinas que ele moveu; o que já não cabia no mapa fica como está até „So übernehmen“ aplicar o mapa inteiro. „Abseits“ também deixa de fora um vizinho com um seamwalk antigo que não o conhece; `nachbarn`, `pruefen` e `status` o mostram como „abseits“. O menu „…“ de um cartão ajusta a transição para essa máquina (como todas as bordas, contínua, só com tecla, bloqueada); uma transição bloqueada mostra um cadeado na emenda. Abaixo do mapa: avisos, legenda, o freio de emergência e o contador da área de transferência. Ao lado: modo da borda com a liberação, ditado e bloqueio; embaixo, o histórico („o mouse está em …“). Decisão `docs/entscheidungen/2026-12-20-netzkarte.md`.
- **Parear:** „mostrar código“ (dígitos grandes, endereço, validade restante, tentativas falhas) ou „entrar“ com endereço e código; as máquinas encontradas na rede aparecem no topo de „entrar“, e um clique preenche o endereço.
- **Arquivos:** arraste arquivos para dentro ou selecione-os, escolha o destino; abaixo, os arquivos recebidos, com „abrir pasta“.
- **Configurações:** todos os campos do config.json com uma explicação, exceto o modo da borda, que a visão geral troca na hora; valores que quebrariam uma função sem aviso (um limite de cópia abaixo de 1 MB, um idioma sem sentido) são recusados ao salvar; um reinício do serviço (botão no banner) os aplica. „Umstellen über andere Karten“ (ligado por padrão) decide se outras máquinas podem mudar as transições desta pelo mapa delas.
- **Verificação:** as mesmas linhas de `seamwalk pruefen`.

O servidor escuta apenas em `127.0.0.1` (porta aleatória) e está dentro do binário; não há nada a instalar. O `seamwalk gui` busca com a chave de acesso um tíquete de uso único (válido por dois minutos); a página o troca por uma chave de sessão que guarda na sua aba e envia como cabeçalho em cada requisição (sem cookie, então outro servidor em 127.0.0.1 nunca a vê). O `seamwalk gui` entrega ao navegador apenas uma página inicial na sua própria pasta de execução, que só você pode ler, então a chave nunca aparece na linha de comando do navegador, do cabeçalho Host correto e, para alterações, do cabeçalho `X-Seamwalk`; páginas web estranhas no mesmo navegador não conseguem chegar até ele assim. Uma segunda chamada de `seamwalk gui` apenas abre outra janela no servidor em execução, e só depois que esse servidor provar que conhece a chave de acesso (a própria chave nunca sai do comando); se a prova faltar, por exemplo porque uma execução que travou deixou o endereço para trás, um novo servidor é iniciado; o servidor se encerra sozinho quando a janela é fechada (`--bleiben` o mantém, `--kein-fenster` apenas mostra o endereço). `seamwalk einrichten --dienst` grava, ao lado da unidade do serviço, também `seamwalk-tray.service`, o atalho `~/.local/share/applications/seamwalk.desktop` e o ícone (`~/.local/share/icons/hicolor/scalable/apps/seamwalk.svg`); o pacote traz os dois em `/usr/share`. O ícone na área do sistema precisa de uma barra com área do sistema (Omarchy: widget `omarchy.tray`, Waybar: módulo `tray`).

## Comandos

| Comando | Efeito |
|---|---|
| `koppeln [ADRESSE] [--seite S] [--ersetzen]` | sem endereço: mostrar um código e aguardar · com endereço: parear ali · `--ersetzen`: substituir a entrada antiga com o mesmo nome |
| `nachbarn` | máquinas pareadas, alcançáveis, tempo de resposta |
| `anordnen [NAME SEITE] [--drueben SEITE]` | mostrar o mapa · alterar um lado; `--drueben` define a borda de lá para uma passagem em canto (precisa do serviço nos dois lados) (o lado oposto se ajusta sozinho; um lado ocupado é recusado; se o outro estava desligado, ele assume a configuração mais nova sozinho no próximo ping) |
| `entkoppeln NAME` | esquecer uma máquina; o vizinho é avisado e também nos esquece. Se o serviço em execução não receber o aviso, o comando falha e o serviço se atualiza em até 15 s |
| `finden` | procurar máquinas seamwalk na rede |
| `status [--folgen] [--json\|--waybar]` | quem tem o mouse, borda, microfone, ditado · `--folgen --json` imprime uma linha JSON por alteração |
| `senden DATEI… [--an NAME]` | arquivos para onde está o mouse, ou para onde ele esteve por último |
| `diktat umschalten` | gravação ligada · desligada, transcrever, inserir |
| `kante nahtlos\|halten\|umschalten` | modo da borda (fica salvo) |
| `kante druecken\|loslassen\|wechseln` | tecla de liberação |
| `kante nahtlos\|halten\|umschalten\|gesperrt\|standard --nachbar NAME` | modo próprio só para o caminho daqui até NAME (`standard`: de novo como todas as bordas); fica salvo em `peers.json` |
| `sperren` | bloquear também as máquinas pareadas (para o `lock_cmd` do hypridle) |
| `abweisen [NAME] [--minuten N]` | encerrar a visita de NAME (sem NAME: do vizinho que está controlando esta máquina) e não deixá-lo entrar por N minutos (padrão 5, `0` cancela); o vizinho fecha a sua borda para cá; vale até o serviço reiniciar |
| `gui [--kein-fenster] [--bleiben]` | interface gráfica (janela); `--kein-fenster` apenas mostra o endereço |
| `tray` | ícone na área do sistema: estado do mouse, menu (ditado, bloqueio, iniciar o serviço), clique abre a interface |
| `einrichten [--dienst]` | sugestão de firewall, unidades do systemd (serviço e ícone), atalhos de teclado |
| `pruefen` | verificação geral, com os limites |
| `vorfuehren [--behalten]` | dois nós neste dispositivo, tudo uma vez |
| `dienst` | serviço em primeiro plano (senão, via systemd) |

## Configurações

`~/.config/seamwalk/config.json` (criado na primeira chamada):

| Campo | Padrão | Significado |
|---|---|---|
| `name` | nome do host | nome desta máquina (a–z, 0–9, hífen) |
| `port`, `kopplungs_port` | 4243, 4244 | canal próprio (tcp, também para o mouse), pareamento (tcp) |
| `notbremse_taste` | 119 (Pause) | código evdev da tecla que devolve o mouse na hora ao repassá-lo; a própria tecla não é repassada. O código de uma tecla é mostrado por `sudo evtest` ou `wev`; `0` a desliga |
| `notbremse_esc` | `true` | três Esc em um segundo também devolvem o mouse (para teclados sem Pause); quem aperta Esc várias vezes seguidas define `false`. Se os dois freios de emergência estiverem desligados, o `seamwalk pruefen` avisa |
| `netz` | `lan` | `lan` (mDNS) ou `tailscale` (máquinas da tailnet; escuta só ali) |
| `im_netz_melden` | `true` | visível via mDNS |
| `platz` | `false` | aqui é onde a pessoa se senta: o mouse começa aqui, e vizinhos com `diktat.mikro` = `platz` gravam aqui enquanto você os controla daqui (os vizinhos ficam sabendo de uma mudança no próximo ping) |
| `kante` | `nahtlos` | `nahtlos`, `halten`, `umschalten` |
| `anordnung_sperren` | `false` | `true`: os mapas de outras máquinas não podem reorganizar esta máquina (ordens e reorganizações vindas de um mapa são recusadas, também quando chegam depois pelo ajuste de lados porque esta máquina estava desligada); o próprio mapa e `seamwalk anordnen` continuam funcionando. Na interface: Configurações, „Umstellen über andere Karten“ |
| `zwischenablage`, `zwischenablage_max_bytes` | `true`, 20 MB | área de transferência compartilhada ligada/desligada, limite |
| `diktat.server` | vazio | máquina que transcreve; vazio = esta |
| `diktat.backend`, `diktat.modell`, `diktat.sprache` | `whisper`, –, `de` | `whisper` (whisper.cpp, modelo `ggml-*.bin`), `superwhisper`, `fake` |
| `diktat.mikro` | `ziel` | `ziel` (onde está o mouse), `platz` (a máquina do posto, se ela estiver controlando esta máquina agora; senão, aqui) ou um nome de máquina |
| `diktat.mikro_verleihen` | `platz` | quem pode gravar com o microfone desta máquina: `platz` (só se ela for a máquina do posto), `alle` (qualquer vizinho pareado), `aus` (ninguém); cada gravação para um vizinho mostra uma notificação |
| `sperre_gemeinsam` | `true` | se um vizinho bloquear com `seamwalk sperren`, esta máquina também é bloqueada (`loginctl lock-session`) |
| `desktop` | detectado | `hyprland`, `wlroots`, `kde`, `gnome`, `x11`, `fake` |
| `downloads` | `~/Downloads/seamwalk` | pasta de destino dos arquivos recebidos; o seamwalk a cria com 0700, uma pasta que você configurar mantém suas permissões |

## Teclas

O seamwalk não vincula teclas sozinho; `seamwalk einrichten` mostra as linhas. Para o Hyprland:

```
bind  = SUPER, F12, exec, seamwalk diktat umschalten
bind  = , Scroll_Lock, exec, seamwalk kante wechseln     # Freigabe umschalten
# oder statt dessen halten:
# bind  = , Scroll_Lock, exec, seamwalk kante druecken
# bindr = , Scroll_Lock, exec, seamwalk kante loslassen
```

A tecla da borda só age na máquina onde está vinculada: na máquina de trabalho (onde a pessoa se senta) ela alterna a borda dessa máquina; enquanto o mouse está lá, ela age na outra máquina e alterna o bloqueio dela, se também estiver vinculada ali. Lá a borda fica aberta no modo `umschalten` até que você volte para a máquina de trabalho.

Bloqueio compartilhado com o hypridle (`~/.config/hypr/hypridle.conf`):

```
general {
    lock_cmd = seamwalk sperren; pidof hyprlock || hyprlock
}
```

A tecla do ditado precisa estar em toda máquina: o seamwalk leva o toque da tecla até onde está o mouse, e o ditado começa ali.

## Waybar

`contrib/waybar/config.jsonc` e `style.css` (no pacote, em `/usr/share/seamwalk/waybar/`): mostram quem tem o mouse – ◆ aqui, ◇ lá, ▣ bloqueado, ● ditado em execução; `fehler` em vermelho (o rótulo em alemão que o módulo exibe) se o config.json estiver quebrado, com o motivo na dica de balão. Um clique alterna a borda, um clique com o botão direito inicia o ditado.

## Segurança

- Pareamento com CPace (PAKE, draft-irtf-cfrg-cpace-21 sobre ristretto255, implementação própria em `internal/cpace`, verificada com os vetores de teste do rascunho; máquinas com 0.5.0 ou anterior pareiam com a variante antiga e precisam ser atualizadas antes): quem não conhece o código recebe uma chave diferente; quem escuta não consegue adivinhar o código depois. A máquina que entra prova a chave primeiro; só então responde a que estava esperando. Além disso, as duas provam que possuem a chave da impressão digital que enviam, então quem conhece o código não consegue registrar a impressão digital de outra máquina; uma máquina com 0.3.3 ou anterior é recusada com o aviso de atualizar as duas. Conexões que não adivinham nenhum código (mudas, lixo) não custam tentativa nem seguram ninguém.
- Depois disso, apenas TLS 1.3 com verificação mútua das impressões digitais dos certificados. Uma máquina não pareada falha no handshake e não recebe nenhum byte de dados de aplicação; `seamwalk entkoppeln` bloqueia imediatamente: conexões em espera, transferências ainda chegando, uma visita em andamento e uma gravação para essa máquina terminam na hora, e uma área de transferência ou um arquivo que já estava completo não é mais aplicado.
- Cada máquina pareada pode manter no máximo 16 conexões ao mesmo tempo, e uma transferência que não avança por 30 s termina. Um estranho com muitos endereços (IPv6 contado por /64) não consegue bloquear as máquinas pareadas no endereço conhecido delas; uma máquina pareada cujo endereço acabou de mudar conta como estranha até que seu primeiro ping chegue, então um estranho no mesmo /64 de IPv6 pode mantê-la fora enquanto continuar insistindo.
- Uma máquina pareada também não consegue inundar esta: ela dispara no máximo um bloqueio a cada 3 s, dados alterados nos pings dela são salvos no máximo a cada 10 s, muitos arquivos seguidos trazem um aviso e um resumo, e handshakes recusados aparecem no registro no máximo uma vez por minuto por remetente. Ela não consegue levar o contador de „quem está com o mouse“ a um fim. Os tickets de sessão estão desativados, então cada conexão verifica a impressão digital de novo.
- Nomes de arquivo perdem qualquer caminho; nada vai parar fora da pasta de destino. Arquivos incompletos são apagados.
- Uma máquina que recebe arquivos reserva espaço para todas as transferências em andamento, assim 1 GiB fica livre mesmo quando vários arquivos chegam ao mesmo tempo; um vizinho envia no máximo quatro arquivos ao mesmo tempo.
- Uma máquina só pode se declarar „ativa“ por conta própria.
- Por padrão, vizinhos só podem gravar com o microfone na máquina do posto (`diktat.mikro_verleihen`); as gravações ficam em `~/.cache/seamwalk/aufnahme` (só você pode ler) e são apagadas depois da transcrição.
- Qualquer vizinho pareado pode transcrever na máquina com o backend de ditado; roda uma transcrição por vez, outras duas esperam (uma por vizinho) e qualquer outra é recusada com uma mensagem. Se o vizinho desligar, a transcrição dele para. Se a máquina de transcrição recusar, a alternativa local avisa.
- Um vizinho que se diz máquina do posto não ganha nada com isso: não abre nenhuma transição bloqueada nem recebe o microfone; `seamwalk pruefen` avisa quando mais de uma máquina diz ser a do posto.
- Pareado significa confiança total: um vizinho pareado pode digitar e clicar na sua máquina (para isso ele abre um fluxo na borda onde está). Pareie apenas máquinas em que você confie até esse ponto.
- O mouse só vai para vizinhos que responderam ao último ping e que conseguem receber o mouse; para uma máquina desligada, a borda continua fechada. Uma visita termina após 2 s sem sinal de vida; se a linha travar com a fila cheia, ela termina na hora, e as teclas mantidas são soltas.
- Área de transferência: cópias que o programa marca como secretas (`x-kde-passwordManagerHint`: KeePassXC, KDE) ficam locais, também quando a marca aparece enquanto o seamwalk lê a cópia. Programas sem essa marca (`pass -c`, `wl-copy`, a maioria das ferramentas de linha de comando) são texto comum para o seamwalk: uma senha copiada assim vai para todas as máquinas e fica no histórico da área de transferência delas. Se não quiser isso, defina `zwischenablage` como `false`.

## Limites

- Passar e receber o mouse funciona hoje apenas sob Wayland com os protocolos wlroots (Hyprland, Sway). KDE e GNOME (portais) e X11 precisam de backends próprios e ainda faltam; essas máquinas participam da área de transferência, dos arquivos e do ditado, mas não do mouse.
- Vários monitores: cada borda fica no monitor mais externo do seu lado (posição via xdg-output); a entrada acontece na borda desse monitor. Quando um monitor é desconectado ou conectado, as faixas acompanham. Testado em desktops Sway invisíveis com monitores deslocados e escala, ainda não numa configuração real de vários monitores. Se o compositor não oferecer xdg-output, o `seamwalk pruefen` avisa.
- A faixa da borda tem 8 pixels de largura e é invisível: nas bordas com vizinho, não se chega a barras de rolagem, cantos quentes nem à borda mais externa de uma barra. Onde você precisa de algo ali, bloqueie a borda (`kante halten` ou `umschalten`), bloqueie só essa transição (`kante gesperrt --nachbar NAME`) ou deixe esse lado sem vizinho.
- Tela de bloqueio: se a máquina que envia bloquear durante uma visita, a visita termina e o mouse volta para casa. Se a que recebe bloquear, o seu teclado digita no campo de senha dela; o caminho de volta pela borda reaparece depois de desbloquear, e o freio de emergência funciona a qualquer momento.
- Layout de teclado: a máquina que envia manda o seu layout no início da visita; a receptora o usa durante essa visita e depois volta ao próprio. Uma máquina com seamwalk v0.1.0 não entende isso; lá continua valendo o layout dela, como antes. A receptora aceita um layout por visita, só logo no início e só depois que o `xkbcli` (libxkbcommon) o compilou como teste; um layout que não compila ou que carrega arquivos (`include`) é recusado, e a visita digita com o layout da própria receptora. Sem `xkbcli`, a receptora fica sempre com o dela; `seamwalk pruefen` avisa.
- A repetição de teclas acontece na máquina receptora, no ritmo dela. Se a rede travar por mais tempo que o atraso de repetição (normalmente 0,6 s) enquanto uma tecla estiver pressionada, o caractere se repete lá até chegar a soltura.
- No máximo quatro vizinhos por máquina, um por borda; para um quinto, primeiro desemparelhe um.
- Arrastar através da borda não existe no Wayland – para arquivos, use `seamwalk senden`.
- KDE e GNOME: lá o ditado digita com `ydotool type`, que envia os caracteres como códigos de tecla dos EUA – num layout alemão, y e z podem estar trocados. O `ydotool` não consegue digitar caracteres fora do ASCII (umlauts): esse texto não é digitado, mas vai para a área de transferência, e uma notificação diz para colá-lo com Ctrl+V. Sob Hyprland, Sway e X11, digitam `wtype` ou `xdotool`, respectivamente.
- GNOME: a área de transferência compartilhada precisa do protocolo Wayland data-control, que o GNOME não oferece; o `seamwalk pruefen` tenta e informa isso. KDE e GNOME não foram testados em máquinas reais.
- Interface: a página foi verificada no Chrome e no Chromium sem cabeça, com sequências de cliques (parear, arrastar pelo caminho de arrastar do navegador, arquivos de até 1,5 GiB, configurações, ditado) contra dois serviços reais; o `seamwalk gui` abre uma janela de aplicativo. O Firefox não foi verificado. O ícone na área do sistema se registra na barra do Omarchy e é consultado por ela; a imagem e o clique no menu numa barra real ainda não foram vistos. O GNOME mostra esses ícones só com uma extensão. Sem um navegador Chromium, o navegador padrão abre a página como uma aba comum.
- Falta um pacote para o AUR: o `PKGBUILD` compila a partir do repositório baixado.
- Tudo foi testado com simulações (desktop falso, entrada falsa, ditado falso) e com dois serviços reais numa mesma máquina; o acesso ao Wayland tem um teste ao vivo (`SEAMWALK_LIVE=1 go test ./internal/input/wayland/`, move o ponteiro real), e o `tests/kopflos.sh` roda o código de entrada real entre dois desktops Sway invisíveis (layouts, repetição, tela de bloqueio, monitores). Uma execução do serviço pronto em duas máquinas Hyprland reais foi confirmada manualmente (`docs/berichte/2026-12-08-echtlauf-erster-test.md`); ainda não confirmados estão os atalhos de teclado (SUPER+…) durante uma visita (o inibidor está embutido; falta saber se o Hyprland o respeita para a faixa), vários monitores, AltGr com outro layout, reinício do receptor no meio de uma visita e a tela de bloqueio. O firewall precisa liberar a porta do canal (4243/tcp) e a porta de pareamento (4244/tcp).

## Desenvolvimento

```
./pruefen.sh        # gofmt, vet, Tests mit Race-Detector, Build, Vorführung, zwei echte Dienste, kopflos, PKGBUILD
tests/kopflos.sh    # nur der Wayland-Lauf: zwei unsichtbare Sways (braucht sway und xkbcli), etwa 1,5 Minuten
```

Sem `sway` e `xkbcli`, `./pruefen.sh` avisa que pula o teste de Wayland. A máquina da CI não tem nenhum dos dois, então a CI não verifica o backend de Wayland; rode `tests/kopflos.sh` localmente antes de um release. Os números de versão são escritos pelo release-please em `cmd/seamwalk/main.go` e `PKGBUILD` (marca `x-release-please-version`, configurações em `release-please-config.json`).

As propriedades que nunca podem quebrar estão em `verify/ledger.tsv` (pareamento, canal, borda, visita, formato de quadro, área de transferência, armazenamento de arquivos, proteção de acesso da interface, menu da bandeja, sistema inteiro); as verificações são os arquivos `props_test.go`, exaustivas sobre modelos pequenos ou por amostragem. `verify/red/` mostra, para cada propriedade, uma falha implantada na qual a verificação falha.

Estrutura: `cmd/seamwalk` (comandos), `internal/pairing` (código), `internal/cpace` (CPace), `internal/channel` (canal mTLS), `internal/trust` (lista de confiança), `internal/input` (interface de entrada, falsa) com `internal/input/wayland` (backend Wayland), `internal/wire` (formato de quadro do fluxo de entrada), `internal/visit` (visita: quem tem o mouse), `internal/node` (serviço), `internal/desktop` (adaptador por desktop), `internal/clip`, `internal/dictation`, `internal/edge`, `internal/discovery`, `internal/ctl` (socket de controle), `internal/demo` (demonstração = teste ponta a ponta), `internal/ui` (aparência no terminal), `internal/gui` (servidor web e página da interface, dentro do binário), `internal/tray` (ícone na área do sistema via D-Bus). Regras para agentes: `AGENTS.md`.

Contribuir: `CONTRIBUTING.md` (mensagens de commit seguem o Conventional Commits; `./pruefen.sh` precisa estar verde). Falhas de segurança devem ser reportadas em privado, veja `SECURITY.md`. A CI (`.github/workflows/ci.yml`) executa `./pruefen.sh`, `sicherheit.yml` verifica com gitleaks, zizmor e OpenSSF Scorecard, `release.yml` cria versões com o release-please.

Licença: GPL-3.0-only.

## Status

Status: 2026-12-20 · ativo, público desde 2026-12-08, versão atual v0.3.2 (v0.3.0: passagem em canto, endurecimento, interface; v0.3.1/v0.3.2: Go 1.27.5 contra falhas do net/http e correções da interface); núcleo de entrada próprio pronto, testes manuais em hardware real pendentes
- **Reformulação (desde 2026-12-08):** o seamwalk captura e reproduz mouse e teclado por conta própria, sem o lan-mouse
  (decisão `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`, plano `docs/plaene/2026-12-08-eigener-kern.md`).
  Pronto: backend Wayland, formato de quadro, fluxo pelo canal protegido, controle de visita com freio de emergência e faixa de borda, lan-mouse removido, o passo 4 (o layout de teclado vai junto, vários monitores com conexão e desconexão, tela de bloqueio, retomar o bloqueio do ponteiro; relatório `docs/berichte/2026-12-09-spike-reste.md`). Em aberto: confirmar o passo 4 em hardware real (ver „Limites“).
- Nova construção com o processo 100x (código novo); o estado anterior com o lan-mouse está superado.
- Publicado em 2026-12-08 como v0.1.0: CI, verificações de segurança, arquivos da comunidade, histórico recomeçado. O histórico anterior (com registros de sessão) fica guardado em privado em `datlippi/seamwalk-historie`.
- Pronto: pareamento, canal próprio, mouse e teclado pela borda (núcleo próprio), disposição, área de transferência, arquivos, ditado com alternativa, status e Waybar, localização via mDNS/Tailscale, pacote e unidade do systemd, interface gráfica (`seamwalk gui`, desde 2026-12-20 com um mapa da rede inteira) e ícone na área do sistema (`seamwalk tray`; decisão `docs/entscheidungen/2026-12-08-gui.md`).
- Em aberto: testes manuais em hardware real (atalhos de teclado, vários monitores, AltGr, tela de bloqueio); backends para KDE/GNOME e X11; teste da área de transferência no KDE/GNOME.
- Não construído (pedidos extras): `seamwalk springen` (levar o ponteiro a uma máquina por tecla) e um plugin próprio para a barra do Omarchy; o módulo do Waybar cobre a exibição.
- Revisão de segurança 2026-12-09 (relatório `docs/berichte/2026-12-09-sicherheitspruefung.md`): desparear encerra na hora conexões retidas, visitas e gravações; a lista de confiança é gravada sob um bloqueio de arquivo; por padrão só a máquina do posto empresta o microfone; a chave da interface não aparece mais na linha de comando do navegador. Desde então a interface usa um tíquete de uso único e um cabeçalho de sessão em vez de um cookie, textos alheios são limpos de caracteres de controle antes de chegar ao terminal ou a uma notificação, a requisição remota `einfuegen` foi removida e o canal limita conexões abertas, tamanho de arquivos e espaço em disco (relatório `docs/berichte/2026-12-09-offene-punkte.md`).
- Verificado: doze rodadas de revisão antes da reformulação (com lan-mouse) e as rodadas de revisão depois dela (2026-12-09/10: código, comportamento, interface, teste de lançamento; a sétima rodada respondeu “pronto para lançar”); 41 propriedades no ledger, todas se mantêm e foram verificadas de novo com mutações em 2026-12-20; relatório `docs/berichte/2026-12-07-pruefung.md`. Mapa do projeto: `floorplan/index.html`.
- Ditados terminam sozinhos após dez minutos (com aviso); o próximo toque transcreve o que foi gravado até então.
- Em aberto: `offen liste --projekt seamwalk`; todos os testes manuais em hardware real estão reunidos em um ponto (O743).
