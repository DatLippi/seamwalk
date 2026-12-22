<!-- translated-from: README.md sha256:214f9313d2a0 -->
<img src="internal/gui/web/icon.svg" alt="" width="72" height="72">

# seamwalk

<!-- languages:start -->
[English](README.md) · [Deutsch](README.de.md) · **Español** · [Português (BR)](README.pt-BR.md)
<!-- languages:end -->

<p align="center">
  <a href="docs/media/seamwalk-film.mp4"><img src="docs/media/seamwalk-film.gif" alt="seamwalk: un ratón y un teclado manejan un portátil de 13″, un equipo de escritorio y un portátil de 17″; la escritura, copiar y pegar y los archivos cruzan las costuras; después la ventana de seamwalk con su mapa de red, el código de emparejamiento y los archivos recibidos" width="800"></a><br>
  <sub>Música generada con Google Flow Music (Lyria 4)</sub>
</p>

Ratón, teclado, portapapeles, archivos y dictado entre varias máquinas Linux – configurado con un código de 6 dígitos, tan fácil como „Mouse without Borders“.

El programa en sí (comandos, mensajes, interfaz) está en alemán.

> **Estado de las pruebas:** En dos máquinas reales con Hyprland, cada una con un monitor, se han confirmado el paso de ida y vuelta, el freno de emergencia (pausa y Esc tres veces), escribir, desplazar, hacer clic, arrastrar, el portapapeles y los archivos
> (`docs/berichte/2026-12-08-echtlauf-erster-test.md`, la última con el estado tras la ronda 2 de revisión). **Probado en dos escritorios Sway invisibles (`tests/kopflos.sh`), aún no en hardware real:** la distribución de teclado que viaja con la visita (AltGr, Shift, Z/Y), la repetición de teclas, Esc tras clics y desplazamiento, ir y volver varias veces, la pantalla de bloqueo en ambos lados, varios monitores incluido desconectarlos y volver a conectarlos, el paso en esquina (sale por la izquierda, entra por abajo). **Probado solo contra simulaciones:** la supresión de atajos de teclado durante una visita, un tiempo de espera más corto tras una caída del Wi-Fi. Aún faltan KDE, GNOME y X11 (ver „Límites“).

```
  ┌───────────┐    ┌───────────────┐    ┌─────────┐
  │ rechner-b │ ◀▶ │ ▸ rechner-a ◂ │ ◀▶ │ laptop  │
  └───────────┘    └───────────────┘    └─────────┘
```

- **El ratón cruza el borde, el teclado lo sigue.** seamwalk lo hace por sí mismo, sin programa adicional: una franja estrecha en el borde de la pantalla capta el puntero, y el flujo viaja por el mismo canal protegido que todo lo demás (Wayland: Hyprland y Sway; otros escritorios wlroots no están probados). Tu distribución de teclado viaja contigo: la otra máquina escribe exactamente como tu propio teclado, aunque tenga otra distribución (AltGr, Z/Y, Shift+2). El freno de emergencia devuelve el ratón de inmediato: pausa o Esc tres veces en menos de un segundo (ambos configurables).
- **Disposición:** `seamwalk anordnen laptop rechts` – la otra máquina toma el lado opuesto por sí misma. También funciona en esquina: `seamwalk anordnen laptop links --drueben unten` (aquí a la izquierda, allá el borde inferior), si ambas tienen la versión 0.3.0 o posterior. Una máquina por borde: el emparejamiento y `anordnen` rechazan un lado ocupado, y `seamwalk pruefen` nombra dos vecinos en un mismo borde que quedaron de una versión anterior.
- **Portapapeles:** Ctrl+C aquí, Ctrl+V allí; texto e imágenes (un formato por copia: texto si se ofrece, si no la imagen – una celda de tabla llega como texto), hasta 20 MB, sin eco. Las listas de archivos (archivos copiados) no se envían ni se aceptan.
  Los archivos copiados en el gestor de archivos no viajan – para eso está `seamwalk senden`.
- **Archivos:** `seamwalk senden urlaub.jpg` aterriza en `~/Downloads/seamwalk/` de la máquina donde está el ratón – o donde estaba hace un momento, en la que visitó por última vez; con `--an NOMBRE` indicas el destino tú mismo. Solo tú puedes leer los archivos recibidos (carpeta 0700, archivos 0600), y un archivo recibe su nombre solo cuando ha llegado completo.
- **Dictado:** pulsa la tecla, habla, pulsa la tecla otra vez – se transcribe en la máquina con la GPU (whisper.cpp) y se inserta donde está el ratón. Si esa máquina falla, transcribe la propia.
- **Modo de borde:** continuo, o bloqueado y abierto solo con una tecla de liberación (mantener o alternar). Una transición concreta puede tener su propio modo, incluso bloqueada del todo: por ejemplo, el portátil de abajo sigue siendo continuo y al de la izquierda solo se llega con la tecla, o no se llega. Una transición bloqueada vale solo para el camino desde aquí: un vecino puede seguir pasando, y el camino de vuelta a la máquina que está controlando esta sigue abierto mientras lo hace. Para rechazar a un vecino, `seamwalk abweisen` en la máquina controlada termina la visita en el acto y no deja entrar a ese vecino durante un rato (5 minutos, si `--minuten` no dice otra cosa); asignado a una tecla, es el freno de emergencia del lado receptor.
- **Interfaz:** `seamwalk gui` abre una ventana con un mapa (toda la red; arrastra cualquier máquina a cualquier casilla para ajustar las transiciones), emparejamiento con código, envío de archivos, ajustes y comprobaciones; `seamwalk tray` pone un icono en la barra.
- **Estado en pantalla:** `seamwalk status`, un módulo de Waybar, notificaciones.
- **Bloqueo compartido:** si bloqueas la máquina de trabajo, las demás también se bloquean (`seamwalk sperren`, p. ej. desde hypridle).

Ejecutar: `go build -o seamwalk ./cmd/seamwalk && ./seamwalk vorfuehren`

Revisado: 2026-12-20 – `./pruefen.sh`

## Probarlo sin una segunda máquina

```
./seamwalk vorfuehren
```

Inicia dos nodos seamwalk en este dispositivo, los empareja con un código y repasa todo una vez: portapapeles de ida y vuelta, una imagen, un archivo con suma de comprobación, dictado a través de la otra máquina, el ratón cruza el borde y regresa, y un desconocido es rechazado. El ratón, el teclado, el micrófono y el portapapeles de esta máquina quedan intactos; cada paso muestra su tiempo.

## Instalación

Requisitos: Linux con Wayland (Hyprland, Sway, KDE; GNOME ver „Límites“) o X11, Go ≥ 1.27.5 para compilar. Bajo Wayland, seamwalk puede ceder y recibir el ratón hoy con los protocolos de wlroots (Hyprland, Sway). Según el escritorio: `wl-clipboard` y `wtype` (wlroots/Hyprland), `ydotool` (KDE/GNOME), `xclip` y `xdotool` (X11); en KDE/GNOME además un `ydotoold` en marcha; `pipewire` para la grabación, `avahi` para encontrar máquinas en la red doméstica, `whisper.cpp` para el dictado, `xkbcli` (libxkbcommon) para adoptar la distribución de teclado de una máquina visitante.

Arch: `makepkg -si` en el repositorio compila e instala el paquete, incluida la unidad de usuario de systemd `seamwalk.service`.

Sin el paquete de Arch (Debian, Fedora, openSUSE, Arch sin makepkg): compila seamwalk con `go build ./cmd/seamwalk`, cópialo a `~/.local/bin` y luego ejecuta `seamwalk einrichten --dienst` – escribe la unidad de usuario `seamwalk.service` en `~/.config/systemd/user/`.

Bajo Sway y bajo Hyprland sin uwsm, `graphical-session.target` no arranca; allí los servicios solo se ejecutan tras el inicio de sesión si la sesión los lanza, y ven las variables de sesión (`WAYLAND_DISPLAY`, `HYPRLAND_INSTANCE_SIGNATURE`) solo tras `import-environment`. Una línea en la configuración de la sesión hace ambas cosas (`exec` en lugar de `exec-once` en Sway):

```
exec-once = systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk
```

`seamwalk einrichten` y `seamwalk pruefen` te avisan cuando hace falta.

En cada máquina:

```
systemctl --user enable --now seamwalk
seamwalk einrichten        # Firewall-Vorschlag, Tastenbindungen
```

Emparejar – en la máquina A:

```
seamwalk koppeln
```

A muestra un código en grandes dígitos y su dirección. En la máquina B:

```
seamwalk koppeln 192.0.2.10        # oder den Namen, wenn mDNS ihn findet (seamwalk finden)
  Wo steht der andere Rechner (192.0.2.10) von hier aus? [links/rechts/oben/unten] (rechts)     # Vorschlag: erste freie Seite
  Code von 192.0.2.10: 481207
```

Después ambas se conocen de forma permanente y ambas muestran el mapa. No se guarda nada hasta que ambos lados están de acuerdo; si uno rechaza, ninguno conserva nada, y el código sigue valiendo. Se rechaza una máquina con el mismo nombre que la propia (entonces cambia `name` en config.json), y también una máquina nueva con un nombre que ya está emparejado. Si es la misma máquina, solo reinstalada, usa `seamwalk koppeln --ersetzen` en el lado con la entrada antigua. El código vale dos minutos, una sola vez, y queda bloqueado tras tres entradas erróneas o seis rechazos. El código se escribe en la pregunta o se da por la entrada estándar (`echo CODE | seamwalk koppeln ADRESSE`), nunca en la línea de órdenes, que cualquier cuenta de la máquina puede leer. Si cambia la dirección de un vecino (nueva IP del router, otro puerto), el servicio la aprende del siguiente ping de ese vecino. Si ambas máquinas han recibido direcciones nuevas, el servicio busca al vecino por su nombre en la red (mDNS o Tailscale) tras tres pings perdidos y solo conserva una dirección que responde con la huella del certificado guardada. Si ya hay una máquina en el lado elegido, el lado que ya tiene un vecino allí rechaza el emparejamiento y nombra el `--seite` correspondiente (solo puede haber una máquina en cada borde); el código sigue valiendo.

`seamwalk pruefen` lo revisa todo: protocolos Wayland para el ratón, herramientas del escritorio, dictado, servicio y cada vecino con su tiempo de respuesta.

## Interfaz

```
seamwalk gui        # Fenster öffnen (Chrome, Chromium, Brave …; sonst der Standardbrowser)
seamwalk tray       # Symbol im Systemabschnitt der Leiste; Klick öffnet das Fenster
```

- **Vista general:** un mapa de toda la red: aparece cada máquina que conoce un vecino emparejado, también las que no están emparejadas con esta (las máquinas comparten sus transiciones en el ping). Cualquier máquina se puede arrastrar a cualquier casilla o mover con las flechas. Las máquinas que se tocan en el mapa tienen una transición en ese lado; las emparejadas que no se tocan quedan „abseits“ (emparejadas, transición cerrada); entre máquinas no emparejadas nunca hay transición (un botón de cadena en la costura explica cómo emparejarlas). Un cambio entre otras dos máquinas viaja como orden por máquinas emparejadas (como mucho seis saltos) hasta una de ellas; una máquina con „Umstellen über andere Karten“ desactivado la rechaza. Al soltar, la nueva transición se ilumina al instante y „Rückgängig“ deshace el movimiento. Un movimiento cambia solo las transiciones de las máquinas que movió; lo que ya no encajaba en el mapa se queda como está hasta que „So übernehmen“ aplica el mapa entero. „Abseits“ también deja fuera a un vecino con un seamwalk antiguo que no lo conoce; `nachbarn`, `pruefen` y `status` lo muestran como „abseits“. El menú „…“ de una tarjeta ajusta la transición a esa máquina (como todos los bordes, continua, solo con tecla, bloqueada); una transición bloqueada muestra un candado en la costura. Bajo el mapa: avisos, leyenda, el freno de emergencia y el contador del portapapeles. Junto a ello: modo de borde con la liberación, dictado y bloqueo; abajo el historial („el ratón está en …“). Decisión `docs/entscheidungen/2026-12-20-netzkarte.md`.
- **Emparejar:** „mostrar código“ (dígitos grandes, dirección, validez restante, intentos fallidos) o „unirse“ con dirección y código; las máquinas encontradas en la red aparecen arriba en „unirse“ y un clic rellena la dirección.
- **Archivos:** arrastra archivos o selecciónalos, elige el destino; debajo, los archivos recibidos, con „abrir carpeta“.
- **Ajustes:** todos los campos de config.json con una explicación, salvo el modo de borde, que la vista general cambia al instante; los valores que romperían una función sin avisar (un límite de copia por debajo de 1 MB, un idioma sin sentido) se rechazan al guardar; un reinicio del servicio (botón en el banner) los aplica. „Umstellen über andere Karten“ (activado por defecto) decide si otras máquinas pueden cambiar las transiciones de esta desde su mapa.
- **Comprobación:** las mismas líneas que `seamwalk pruefen`.

El servidor escucha solo en `127.0.0.1` (puerto aleatorio) y está dentro del binario; no hay nada que instalar. `seamwalk gui` obtiene con la clave de acceso un ticket de un solo uso (válido dos minutos); la página lo cambia por una clave de sesión que guarda en su pestaña y envía como cabecera en cada petición (sin cookie, así otro servidor en 127.0.0.1 nunca la ve). `seamwalk gui` solo entrega al navegador una página de inicio en su propia carpeta de ejecución que solo tú puedes leer, así la clave nunca aparece en la línea de comandos del navegador, la cabecera Host correcta y, para los cambios, la cabecera `X-Seamwalk`; las páginas web ajenas en el mismo navegador no llegan así. Una segunda llamada a `seamwalk gui` solo abre otra ventana en el servidor en marcha, y solo después de que ese servidor haya demostrado que conoce la clave de acceso (la clave misma nunca sale del comando); si falta la prueba, por ejemplo porque una ejecución que falló dejó su dirección atrás, se inicia un servidor nuevo; el servidor termina por sí mismo al cerrarse la ventana (`--bleiben` lo mantiene, `--kein-fenster` solo muestra la dirección). `seamwalk einrichten --dienst` escribe, junto a la unidad del servicio, también `seamwalk-tray.service`, el lanzador `~/.local/share/applications/seamwalk.desktop` y el icono (`~/.local/share/icons/hicolor/scalable/apps/seamwalk.svg`); el paquete los instala bajo `/usr/share`. El icono en el área del sistema necesita una barra con área de sistema (Omarchy: widget `omarchy.tray`, Waybar: módulo `tray`).

## Comandos

| Comando | Efecto |
|---|---|
| `koppeln [ADRESSE] [--seite S] [--ersetzen]` | sin dirección: mostrar un código y esperar · con dirección: emparejar allí · `--ersetzen`: reemplazar la entrada antigua con el mismo nombre |
| `nachbarn` | máquinas emparejadas, alcanzables, tiempo de respuesta |
| `anordnen [NAME SEITE] [--drueben SEITE]` | mostrar el mapa · cambiar un lado; `--drueben` fija el borde de allá para un paso en esquina (necesita el servicio en ambos lados) (el lado opuesto se ajusta solo; un lado ocupado se rechaza; si el otro estaba apagado, toma el ajuste más reciente por sí mismo en el siguiente ping) |
| `entkoppeln NAME` | olvidar una máquina; el vecino recibe aviso y también nos olvida. Si el servicio en marcha no recibe el aviso, el comando falla y el servicio se pone al día en 15 s como máximo |
| `finden` | buscar máquinas seamwalk en la red |
| `status [--folgen] [--json\|--waybar]` | quién tiene el ratón, borde, micrófono, dictado · `--folgen --json` imprime una línea JSON por cada cambio |
| `senden DATEI… [--an NAME]` | archivos a donde está el ratón, o donde estuvo por última vez |
| `diktat umschalten` | grabación activada · desactivada, transcribir, insertar |
| `kante nahtlos\|halten\|umschalten` | modo de borde (se guarda) |
| `kante druecken\|loslassen\|wechseln` | tecla de liberación |
| `kante nahtlos\|halten\|umschalten\|gesperrt\|standard --nachbar NAME` | modo propio solo para el camino de aquí a NAME (`standard`: otra vez como todos los bordes); se guarda en `peers.json` |
| `sperren` | bloquear también las máquinas emparejadas (para `lock_cmd` de hypridle) |
| `abweisen [NAME] [--minuten N]` | terminar la visita de NAME (sin NAME: del vecino que controla esta máquina) y no dejarlo entrar durante N minutos (por defecto 5, `0` lo anula); el vecino cierra su borde hacia aquí; dura hasta que se reinicia el servicio |
| `gui [--kein-fenster] [--bleiben]` | interfaz gráfica (ventana); `--kein-fenster` solo muestra la dirección |
| `tray` | icono en el área del sistema: estado del ratón, menú (dictado, bloqueo, iniciar el servicio), clic abre la interfaz |
| `einrichten [--dienst]` | sugerencia de cortafuegos, unidades de systemd (servicio e icono), asignaciones de teclas |
| `pruefen` | comprobación general, con los límites |
| `vorfuehren [--behalten]` | dos nodos en este dispositivo, todo una vez |
| `dienst` | servicio en primer plano (si no, mediante systemd) |

## Ajustes

`~/.config/seamwalk/config.json` (se crea en la primera llamada):

| Campo | Predeterminado | Significado |
|---|---|---|
| `name` | nombre de host | nombre de esta máquina (a–z, 0–9, guion) |
| `port`, `kopplungs_port` | 4243, 4244 | canal propio (tcp, también para el ratón), emparejamiento (tcp) |
| `notbremse_taste` | 119 (Pausa) | código evdev de la tecla que devuelve el ratón de inmediato al cederlo; la propia tecla no se transmite. El código de una tecla lo muestra `sudo evtest` o `wev`; `0` la desactiva |
| `notbremse_esc` | `true` | tres Esc en un segundo también devuelven el ratón (para teclados sin Pausa); quien pulse Esc varias veces seguidas pone `false`. Si ambos frenos de emergencia están desactivados, `seamwalk pruefen` avisa |
| `netz` | `lan` | `lan` (mDNS) o `tailscale` (máquinas de la tailnet; escucha solo allí) |
| `im_netz_melden` | `true` | visible mediante mDNS |
| `platz` | `false` | aquí es donde uno se sienta: el ratón empieza aquí, y los vecinos con `diktat.mikro` = `platz` graban aquí mientras los controlas desde aquí (los vecinos conocen un cambio en el siguiente ping) |
| `kante` | `nahtlos` | `nahtlos`, `halten`, `umschalten` |
| `anordnung_sperren` | `false` | `true`: los mapas de otras máquinas no pueden reorganizar esta máquina (se rechazan los encargos y las reorganizaciones desde un mapa, también cuando llegan más tarde por el ajuste de lados porque esta máquina estaba apagada); su propio mapa y `seamwalk anordnen` siguen funcionando. En la interfaz: Ajustes, „Umstellen über andere Karten“ |
| `zwischenablage`, `zwischenablage_max_bytes` | `true`, 20 MB | portapapeles compartido activado/desactivado, límite |
| `diktat.server` | vacío | máquina que transcribe; vacío = esta |
| `diktat.backend`, `diktat.modell`, `diktat.sprache` | `whisper`, –, `de` | `whisper` (whisper.cpp, modelo `ggml-*.bin`), `superwhisper`, `fake` |
| `diktat.mikro` | `ziel` | `ziel` (donde está el ratón), `platz` (la máquina del puesto, si está controlando esta máquina en este momento; si no, aquí) o un nombre de máquina |
| `diktat.mikro_verleihen` | `platz` | quién puede grabar con el micrófono de esta máquina: `platz` (solo si es la máquina del puesto), `alle` (cualquier vecino emparejado), `aus` (nadie); cada grabación para un vecino muestra un aviso |
| `sperre_gemeinsam` | `true` | si un vecino se bloquea con `seamwalk sperren`, esta máquina también se bloquea (`loginctl lock-session`) |
| `desktop` | detectado | `hyprland`, `wlroots`, `kde`, `gnome`, `x11`, `fake` |
| `downloads` | `~/Downloads/seamwalk` | carpeta de destino para los archivos recibidos; seamwalk la crea con 0700, una carpeta que configures conserva sus permisos |

## Teclas

seamwalk no asigna teclas por sí mismo; `seamwalk einrichten` muestra las líneas. Para Hyprland:

```
bind  = SUPER, F12, exec, seamwalk diktat umschalten
bind  = , Scroll_Lock, exec, seamwalk kante wechseln     # Freigabe umschalten
# oder statt dessen halten:
# bind  = , Scroll_Lock, exec, seamwalk kante druecken
# bindr = , Scroll_Lock, exec, seamwalk kante loslassen
```

La tecla de borde solo actúa en la máquina donde está asignada: en la máquina de trabajo (donde uno se sienta) conmuta el borde de esa máquina; mientras el ratón está allí, actúa en la otra máquina y conmuta su bloqueo, si también está asignada allí. Allí el borde permanece abierto en modo `umschalten` hasta que uno vuelve a la máquina de trabajo.

Bloqueo compartido con hypridle (`~/.config/hypr/hypridle.conf`):

```
general {
    lock_cmd = seamwalk sperren; pidof hyprlock || hyprlock
}
```

La tecla de dictado debe estar en cada máquina: seamwalk lleva la pulsación allí donde está el ratón, y allí empieza el dictado.

## Waybar

`contrib/waybar/config.jsonc` y `style.css` (en el paquete bajo `/usr/share/seamwalk/waybar/`): muestran quién tiene el ratón – ◆ aquí, ◇ allí, ▣ bloqueado, ● dictado en marcha; `fehler` en rojo (la etiqueta en alemán que muestra el módulo) si config.json está roto, con el motivo en la información emergente. Un clic conmuta el borde, un clic derecho inicia el dictado.

## Seguridad

- Emparejamiento con CPace (PAKE, draft-irtf-cfrg-cpace-21 sobre ristretto255, implementación propia en `internal/cpace`, comprobada con los vectores de prueba del borrador; las máquinas con 0.5.0 o anterior emparejan con la variante antigua y deben actualizarse primero): quien no conoce el código obtiene una clave distinta; un espía no puede adivinar el código después. La máquina que se une demuestra primero la clave; solo entonces responde la que espera. Además, ambas máquinas demuestran que poseen la clave de la huella que envían, así que quien conoce el código no puede registrar la huella de otra máquina; una máquina con 0.3.3 o anterior se rechaza con el aviso de actualizar las dos. Las conexiones que no adivinan ningún código (mudas, basura) no cuestan ningún intento ni detienen a nadie.
- Después, solo TLS 1.3 con comprobación mutua de las huellas de los certificados. Una máquina no emparejada falla en el saludo y no recibe ni un byte de datos de aplicación; `seamwalk entkoppeln` bloquea de inmediato: las conexiones en espera, las transferencias que aún llegan, una visita en curso y una grabación para esa máquina terminan enseguida, y un portapapeles o un archivo que ya estaba completo ya no se aplica.
- Cada máquina emparejada puede mantener como máximo 16 conexiones a la vez, y una transferencia que no avanza durante 30 s termina. Un extraño con muchas direcciones (IPv6 contado por /64) no puede bloquear a las máquinas emparejadas en su dirección conocida; una máquina emparejada cuya dirección acaba de cambiar cuenta como extraña hasta que su primer ping llega, así que un extraño en el mismo /64 de IPv6 puede mantenerla fuera mientras siga insistiendo.
- Una máquina emparejada tampoco puede inundar a esta: provoca como máximo un bloqueo cada 3 s, los datos cambiados en sus pings se guardan como máximo cada 10 s, muchos archivos seguidos traen un aviso y un resumen, y los saludos rechazados aparecen en el registro como máximo una vez por minuto por remitente. No puede llevar el contador de „quién tiene el ratón“ a un final. Los tickets de sesión están desactivados, así que cada conexión vuelve a comprobar la huella.
- Los nombres de archivo pierden cualquier ruta; nada llega fuera de la carpeta de destino. Los archivos incompletos se borran.
- Una máquina que recibe archivos reserva espacio para todas las transferencias en curso, así queda libre 1 GiB aunque lleguen varios archivos a la vez; un vecino envía como máximo cuatro archivos al mismo tiempo.
- Una máquina solo puede declararse a sí misma como „activa“.
- Por defecto, los vecinos solo pueden grabar con el micrófono en la máquina del puesto (`diktat.mikro_verleihen`); las grabaciones quedan en `~/.cache/seamwalk/aufnahme` (solo tú puedes leerla) y se borran tras transcribir.
- Cualquier vecino emparejado puede transcribir en la máquina con el backend de dictado; se ejecuta una transcripción a la vez, otras dos esperan (una por vecino) y cualquier otra se rechaza con un mensaje. Si el vecino cuelga, su transcripción se detiene. Si la máquina de transcripción la rechaza, la alternativa local lo indica.
- Un vecino que se presenta como máquina del puesto no gana nada con ello: no abre ninguna transición bloqueada ni obtiene el micrófono; `seamwalk pruefen` avisa cuando más de una máquina dice ser la del puesto.
- Emparejado significa confianza plena: un vecino emparejado puede escribir y hacer clic en tu máquina (para ello abre un flujo en el borde donde está). Empareja solo máquinas en las que confíes hasta ese punto.
- El ratón solo va a vecinos que respondieron al último ping y que pueden recibirlo; hacia una máquina apagada el borde permanece cerrado. Una visita termina tras 2 s sin señales de vida; si la línea se cuelga con la cola llena, termina de inmediato, y las teclas mantenidas se sueltan.
- Portapapeles: las copias que su programa marca como secretas (`x-kde-passwordManagerHint`: KeePassXC, KDE) se quedan en local, también cuando la marca aparece mientras seamwalk lee la copia. Los programas sin esa marca (`pass -c`, `wl-copy`, la mayoría de herramientas de línea de comandos) son texto corriente para seamwalk: una contraseña copiada así llega a todas las máquinas y queda en su historial del portapapeles. Si no lo quieres, pon `zwischenablage` en `false`.

## Límites

- Ceder y recibir el ratón funciona hoy solo bajo Wayland con los protocolos de wlroots (Hyprland, Sway). KDE y GNOME (portales) y X11 necesitan sus propios backends y aún faltan; esas máquinas participan en el portapapeles, los archivos y el dictado, pero no en el ratón.
- Varios monitores: cada borde está en el monitor más externo de su lado (posición mediante xdg-output); la entrada ocurre en el borde de ese monitor. Al desconectar o conectar un monitor, las franjas se mueven con él. Probado en escritorios Sway invisibles con monitores desplazados y escalado, aún no en una configuración real de varios monitores. Si el compositor no ofrece xdg-output, `seamwalk pruefen` avisa.
- La franja del borde tiene 8 píxeles de ancho y es invisible: en los bordes con vecino no se llega a barras de desplazamiento, esquinas activas ni al borde más externo de una barra. Si allí necesitas algo, bloquea el borde (`kante halten` o `umschalten`), bloquea solo esa transición (`kante gesperrt --nachbar NAME`) o deja ese lado sin vecino.
- Pantalla de bloqueo: si la máquina que envía se bloquea durante una visita, la visita termina y el ratón vuelve a casa. Si se bloquea la que recibe, tu teclado escribe en su campo de contraseña; el camino de vuelta por el borde reaparece tras desbloquear, y el freno de emergencia funciona en todo momento.
- Distribución de teclado: la máquina que envía manda su distribución al empezar la visita; la receptora la usa durante esa visita y después vuelve a la suya. Una máquina con seamwalk v0.1.0 no lo entiende; allí sigue valiendo su propia distribución. La receptora acepta una distribución por visita, solo justo al empezar y solo después de que `xkbcli` (libxkbcommon) la haya compilado de prueba; una distribución que no compila o que carga archivos (`include`) se rechaza, y la visita escribe con la distribución propia de la receptora. Sin `xkbcli`, la receptora siempre se queda con la suya; `seamwalk pruefen` lo indica.
- La repetición de teclas la hace la máquina receptora, a su propio ritmo. Si la red se atasca más que el retardo de repetición (normalmente 0,6 s) mientras se mantiene una tecla, el carácter se repite allí hasta que llega la liberación.
- Como máximo cuatro vecinos por máquina, uno por borde; para un quinto, primero desemparejar uno.
- Arrastrar a través del borde no existe bajo Wayland – para archivos, `seamwalk senden`.
- KDE y GNOME: allí el dictado escribe con `ydotool type`, que envía los caracteres como códigos de tecla de EE. UU. – en una distribución alemana, y y z pueden estar intercambiadas. `ydotool` no puede escribir caracteres fuera de ASCII (ü, ä, ö): ese texto no se escribe, sino que va al portapapeles, y una notificación indica pegarlo con Ctrl+V. Bajo Hyprland, Sway y X11 escriben `wtype` o `xdotool`, respectivamente.
- GNOME: el portapapeles compartido necesita el protocolo de Wayland data-control, que GNOME no ofrece; `seamwalk pruefen` lo prueba y lo informa. KDE y GNOME no están probados en máquinas reales.
- Interfaz: la página se ha comprobado en Chrome y Chromium sin cabeza con secuencias de clics (emparejar, arrastrar por la ruta de arrastre del navegador, archivos de hasta 1,5 GiB, ajustes, dictado) contra dos servicios reales; `seamwalk gui` abre una ventana de aplicación. Firefox no está comprobado. El icono del área del sistema se registra en la barra de Omarchy y esta lo consulta; la imagen y el clic en el menú en una barra real aún no se han visto. GNOME muestra estos iconos solo con una extensión. Sin un navegador Chromium, el navegador predeterminado abre la página como una pestaña normal.
- Falta un paquete para el AUR: `PKGBUILD` compila desde el repositorio descargado.
- Todo está probado con simulaciones (escritorio falso, entrada falsa, dictado falso) y con dos servicios reales en una misma máquina; el acceso a Wayland tiene una prueba en vivo (`SEAMWALK_LIVE=1 go test ./internal/input/wayland/`, mueve el puntero real), y `tests/kopflos.sh` ejecuta el código de entrada real entre dos escritorios Sway invisibles (distribuciones, repetición, pantalla de bloqueo, monitores). Una ejecución del servicio terminado en dos máquinas Hyprland reales está confirmada a mano (`docs/berichte/2026-12-08-echtlauf-erster-test.md`); sin confirmar siguen los atajos de teclado (SUPER+…) durante una visita (el inhibidor está integrado; queda por comprobar si Hyprland lo respeta para la franja), varios monitores, AltGr con otra distribución, el reinicio del receptor en mitad de una visita y la pantalla de bloqueo. El cortafuegos debe permitir el puerto del canal (4243/tcp) y el de emparejamiento (4244/tcp).

## Desarrollo

```
./pruefen.sh        # gofmt, vet, Tests mit Race-Detector, Build, Vorführung, zwei echte Dienste, kopflos, PKGBUILD
tests/kopflos.sh    # nur der Wayland-Lauf: zwei unsichtbare Sways (braucht sway und xkbcli), etwa 1,5 Minuten
```

Sin `sway` y `xkbcli`, `./pruefen.sh` avisa de que se salta la prueba de Wayland. El equipo de CI no tiene ninguno de los dos, así que la CI no comprueba el backend de Wayland; ejecuta `tests/kopflos.sh` en local antes de publicar una versión. Los números de versión los escribe release-please en `cmd/seamwalk/main.go` y `PKGBUILD` (marca `x-release-please-version`, ajustes en `release-please-config.json`).

Las propiedades que nunca deben romperse están en `verify/ledger.tsv` (emparejamiento, canal, borde, visita, formato de trama, portapapeles, almacenamiento de archivos, protección de acceso de la interfaz, menú de la bandeja, sistema completo); las comprobaciones son los archivos `props_test.go`, exhaustivas sobre modelos pequeños o como muestra. `verify/red/` muestra, por propiedad, un fallo implantado con el que la comprobación falla.

Estructura: `cmd/seamwalk` (comandos), `internal/pairing` (código), `internal/cpace` (CPace), `internal/channel` (canal mTLS), `internal/trust` (lista de confianza), `internal/input` (interfaz de entrada, falsa) con `internal/input/wayland` (backend de Wayland), `internal/wire` (formato de trama del flujo de entrada), `internal/visit` (visita: quién tiene el ratón), `internal/node` (servicio), `internal/desktop` (adaptador por escritorio), `internal/clip`, `internal/dictation`, `internal/edge`, `internal/discovery`, `internal/ctl` (socket de control), `internal/demo` (demostración = prueba de extremo a extremo), `internal/ui` (aspecto en terminal), `internal/gui` (servidor web y página de la interfaz, en el binario), `internal/tray` (icono en el área del sistema mediante D-Bus). Reglas para agentes: `AGENTS.md`.

Colaborar: `CONTRIBUTING.md` (los mensajes de commit siguen Conventional Commits; `./pruefen.sh` debe estar en verde). Informa de los fallos de seguridad en privado, ver `SECURITY.md`. CI (`.github/workflows/ci.yml`) ejecuta `./pruefen.sh`, `sicherheit.yml` comprueba con gitleaks, zizmor y OpenSSF Scorecard, `release.yml` crea versiones con release-please.

Licencia: GPL-3.0-only.

## Estado

Estado: 2026-12-20 · activo, público desde el 2026-12-08, versión actual v0.3.2 (v0.3.0: paso en esquina, endurecimiento, interfaz; v0.3.1/v0.3.2: Go 1.27.5 contra fallos de net/http y correcciones de la interfaz); núcleo de entrada propio terminado, pruebas manuales en hardware real pendientes
- **Reconstrucción (desde el 2026-12-08):** seamwalk captura y reproduce el ratón y el teclado por sí mismo, sin lan-mouse
  (decisión `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`, plan `docs/plaene/2026-12-08-eigener-kern.md`).
  Hecho: backend de Wayland, formato de trama, flujo por el canal protegido, control de visitas con freno de emergencia y franja de borde, lan-mouse eliminado, el paso 4 (la distribución de teclado viaja con la visita, varios monitores con conexión y desconexión, pantalla de bloqueo, volver a tomar el bloqueo del puntero; informe `docs/berichte/2026-12-09-spike-reste.md`). Pendiente: confirmar el paso 4 en hardware real (ver „Límites“).
- Nueva versión con el proceso 100x (código nuevo); el estado anterior con lan-mouse queda superado.
- Publicado el 2026-12-08 como v0.1.0: CI, comprobaciones de seguridad, archivos de la comunidad, historial empezado de nuevo. El historial anterior (con registros de sesiones) se guarda en privado en `datlippi/seamwalk-historie`.
- Hecho: emparejamiento, canal propio, ratón y teclado a través del borde (núcleo propio), disposición, portapapeles, archivos, dictado con alternativa, estado y Waybar, búsqueda por mDNS/Tailscale, paquete y unidad de systemd, interfaz gráfica (`seamwalk gui`, desde 2026-12-20 con un mapa de toda la red) e icono en el área del sistema (`seamwalk tray`; decisión `docs/entscheidungen/2026-12-08-gui.md`).
- Pendiente: pruebas a mano en hardware real (atajos de teclado, varios monitores, AltGr, pantalla de bloqueo); backends para KDE/GNOME y X11; prueba del portapapeles en KDE/GNOME.
- No construido (deseos adicionales): `seamwalk springen` (mover el puntero a una máquina con una tecla) y un plugin propio para la barra de Omarchy; el módulo de Waybar cubre la visualización.
- Revisión de seguridad 2026-12-09 (informe `docs/berichte/2026-12-09-sicherheitspruefung.md`): desemparejar termina al instante las conexiones retenidas, las visitas y las grabaciones; la lista de confianza se escribe bajo un bloqueo de archivo; por defecto solo la máquina del puesto presta el micrófono; la clave de la interfaz ya no aparece en la línea de comandos del navegador. Desde entonces la interfaz usa un ticket de un solo uso y una cabecera de sesión en lugar de una cookie, los textos ajenos se limpian de caracteres de control antes de llegar al terminal o a una notificación, la petición remota `einfuegen` se eliminó y el canal limita las conexiones abiertas, el tamaño de los archivos y el espacio en disco (informe `docs/berichte/2026-12-09-offene-punkte.md`).
- Comprobado: doce rondas de revisión antes de la reconstrucción (con lan-mouse) y las rondas de revisión posteriores (2026-12-09/10: código, comportamiento, interfaz, prueba de lanzamiento; la séptima ronda respondió «listo para publicar»); 41 propiedades en el ledger, todas se cumplen y se volvieron a comprobar con mutaciones el 2026-12-20; informe `docs/berichte/2026-12-07-pruefung.md`. Mapa del proyecto: `floorplan/index.html`.
- Los dictados terminan solos tras diez minutos (con aviso); la siguiente pulsación transcribe lo grabado hasta entonces.
- Pendiente: `offen liste --projekt seamwalk`; todas las pruebas manuales en hardware real están reunidas en un punto (O743).
