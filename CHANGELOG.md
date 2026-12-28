# Changelog

## [0.8.0](https://github.com/DatLippi/seamwalk/compare/v0.7.0...v0.8.0) (2026-12-28)


### Features

* **input:** EI protocol for KDE and GNOME (O1181) ([#43](https://github.com/DatLippi/seamwalk/issues/43)) ([78e28a3](https://github.com/DatLippi/seamwalk/commit/78e28a3a552b83c082039e86ade2eef46b8b54e8))
* **input:** portal sessions for KDE and GNOME (O1188) ([#46](https://github.com/DatLippi/seamwalk/issues/46)) ([17b3538](https://github.com/DatLippi/seamwalk/commit/17b35387a54bee1c27cf37ffd2f401a68ed56a56))
* **input:** receive a visit on KDE and GNOME (O1196) ([#47](https://github.com/DatLippi/seamwalk/issues/47)) ([00267fc](https://github.com/DatLippi/seamwalk/commit/00267fc5caf2f944bcd8d5d501ffd3d6f69a11c3))
* **input:** send a visit from KDE and GNOME (O1213) ([#48](https://github.com/DatLippi/seamwalk/issues/48)) ([a1e305b](https://github.com/DatLippi/seamwalk/commit/a1e305ba5a9404b2ee6ec9b7e4b031850a5a2918))
* mouse sharing on KDE and GNOME, with consent explained first (O1222) ([#49](https://github.com/DatLippi/seamwalk/issues/49)) ([474d266](https://github.com/DatLippi/seamwalk/commit/474d266959fd7c7b5ab7019d97d620c65255913a))

## [0.7.0](https://github.com/DatLippi/seamwalk/compare/v0.6.0...v0.7.0) (2026-12-28)


### ⚠ BREAKING CHANGES

* settings files and command names are English; old names keep working in 0.7.x with a note on stderr.

### Features

* English everywhere; 0.6 settings upgrade on first start ([#33](https://github.com/DatLippi/seamwalk/issues/33)) ([7b134ea](https://github.com/DatLippi/seamwalk/commit/7b134ead96afc4de893ea5732526b841741b4987))

## [0.6.0](https://github.com/DatLippi/seamwalk/compare/v0.5.0...v0.6.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* Rechner mit seamwalk 0.5.0 oder älter können sich mit dieser Version nicht mehr koppeln; beide Seiten aktualisieren. Bestehende Kopplungen bleiben gültig.

### Features

* Kopplung mit CPace nach draft-irtf-cfrg-cpace-21 (O818) ([#29](https://github.com/DatLippi/seamwalk/issues/29)) ([cb70924](https://github.com/DatLippi/seamwalk/commit/cb709240206dc06879d68ebc40ca912b57ba5a19))


### Bug Fixes

* **config:** eine geleerte Diktatsprache (automatisch) blieb beim Speichern nicht erhalten, weil sprache omitempty trug und Load die Vorgabe de einsetzte; gefunden von FuzzLoad. ([533bc69](https://github.com/DatLippi/seamwalk/commit/533bc692a4643480145b88889075172c3863c48f))
* **config:** leere Diktat-Sprache bleibt beim Speichern erhalten; Fuzz-Ziele (O818) ([#31](https://github.com/DatLippi/seamwalk/issues/31)) ([533bc69](https://github.com/DatLippi/seamwalk/commit/533bc692a4643480145b88889075172c3863c48f))
* gesperrter Rechner übernimmt Kartenänderungen auch nicht über den Seitenabgleich (O831) ([#27](https://github.com/DatLippi/seamwalk/issues/27)) ([8422bbf](https://github.com/DatLippi/seamwalk/commit/8422bbfeea643498c07ffa6fa49963c28fa67ef1))
* Karte zeigt beim ausgeschalteten ersten Ende einen Hinweis statt eines Fehlers (O830) ([#30](https://github.com/DatLippi/seamwalk/issues/30)) ([159531c](https://github.com/DatLippi/seamwalk/commit/159531cedee1a2b30bc0faee52ca4a312918a12f))

## [0.5.0](https://github.com/DatLippi/seamwalk/compare/v0.4.0...v0.5.0) (2026-12-21)


### Features

* Übersicht als Netzkarte – alle Rechner sehen, frei verschieben ([#24](https://github.com/DatLippi/seamwalk/issues/24)) ([fdfb230](https://github.com/DatLippi/seamwalk/commit/fdfb230c70f0bc677400987872a54dd8b6d4ba02))

## [0.4.0](https://github.com/DatLippi/seamwalk/compare/v0.3.3...v0.4.0) (2026-12-20)


### Features

* **besuch:** seamwalk abweisen; eine Kante, ein Nachbar; keine hängenden Tasten nach Besuchsende (S10, S15, S16, S23) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))


### Bug Fixes

* **dateien:** private empfangene Dateien, Teilname bis zum Ende, strenge peers.json (S19, S36, S37, S38) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))
* **desktop:** Zwischenablage mit Grenzen und ohne Dateilisten, Meldungen maskiert, Rekorder endet mit dem Dienst (S13, S14, S17, S18, S26, S35, S44) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))
* **gui:** Schutzköpfe auf jeder Antwort und Leerlaufgrenze (S41, S42) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))
* **kopplung:** Code nie in der Befehlszeile, Besitznachweis für den Fingerabdruck, Grenzen gegen Fremde (S11, S12, S20, S21, S27, S28, S39) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))
* **lieferkette:** Übersetzungsaufträge begrenzt, Werkzeuge fest, Dienst-Unit gehärtet (S45, S48, S49, S50) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))
* **netz:** Ratenbremsen, Entkoppeln ohne Neuladen erkannt, Funde im Netz geprüft, Zähler ohne Ende, keine Sitzungs-Tickets (S22, S29, S30, S31, S33, S43) ([660d864](https://github.com/DatLippi/seamwalk/commit/660d864523a2ba2cbc6aec315fc74548af46abaa))

## [0.3.3](https://github.com/DatLippi/seamwalk/compare/v0.3.2...v0.3.3) (2026-12-20)


### Bug Fixes

* **diktat:** eine Transkription zur Zeit, Plattenplatz für laufende Dateien vorgemerkt ([34afd49](https://github.com/DatLippi/seamwalk/commit/34afd498d76c07a87242293eae4e39909234330a))
* **eingabe:** fremde Tastaturbelegung nur geprüft und einmal je Besuch ([34afd49](https://github.com/DatLippi/seamwalk/commit/34afd498d76c07a87242293eae4e39909234330a))
* **gui:** Ticket nur gegen Beleg, die Oberfläche beweist den Schlüssel ([34afd49](https://github.com/DatLippi/seamwalk/commit/34afd498d76c07a87242293eae4e39909234330a))
* **kanal:** Grenzen nach dem Kopf und je Absender, Wirkung nur solange gekoppelt ([34afd49](https://github.com/DatLippi/seamwalk/commit/34afd498d76c07a87242293eae4e39909234330a))
* **kante:** Platz-Angabe eines Nachbarn öffnet keinen Übergang und holt kein Mikrofon ([34afd49](https://github.com/DatLippi/seamwalk/commit/34afd498d76c07a87242293eae4e39909234330a))

## [0.3.2](https://github.com/DatLippi/seamwalk/compare/v0.3.1...v0.3.2) (2026-12-20)


### Bug Fixes

* **gui:** „Gekoppelt mit …“ nur im Tab, der den Code zeigte; Verlassen bricht keinen neuen Code mehr ab (O693) ([#16](https://github.com/DatLippi/seamwalk/issues/16)) ([13542bf](https://github.com/DatLippi/seamwalk/commit/13542bf873fbe83258182db33bc6f80862d774ce))

## [0.3.1](https://github.com/DatLippi/seamwalk/compare/v0.3.0...v0.3.1) (2026-12-20)


### Bug Fixes

* **gui:** lange Rechnernamen ohne Bindestrich werden umbrochen statt abgeschnitten, auch auf der eigenen Karte (O699, O702) ([#14](https://github.com/DatLippi/seamwalk/issues/14)) ([abadd20](https://github.com/DatLippi/seamwalk/commit/abadd203715494569568c56a5df27345516049e3))

## [0.3.0](https://github.com/DatLippi/seamwalk/compare/v0.2.2...v0.3.0) (2026-12-19)


### Features

* Übergang über Eck, Härtung, Oberfläche ([#4](https://github.com/DatLippi/seamwalk/issues/4)) ([a34b52b](https://github.com/DatLippi/seamwalk/commit/a34b52b4a282a17aba5ac5194ddcbdb966e75956))


### Bug Fixes

* **build:** Go 1.27.5 wegen net/http-Lücken (GO-2026-7049/7051/7052); Stand in den README auf 0.3.0 ([#12](https://github.com/DatLippi/seamwalk/issues/12)) ([e82ed40](https://github.com/DatLippi/seamwalk/commit/e82ed40342f0d8c578815193d87035b4c809562d))

## [0.2.2](https://github.com/DatLippi/seamwalk/compare/v0.2.1...v0.2.2) (2026-12-10)


### Bug Fixes

* **build:** Modulpfad github.com/datlippi/seamwalk ([#6](https://github.com/DatLippi/seamwalk/issues/6)) ([e65a26c](https://github.com/DatLippi/seamwalk/commit/e65a26c568412fa5f6c5c0bc96906bef7206827a))

## [0.2.1](https://github.com/lippistudio/seamwalk/compare/v0.2.0...v0.2.1) (2026-12-09)


### Bug Fixes

* Kanal prüft und führt Verbindungen in einem Schritt; Tests fangen die letzten überlebenden Mutanten (O433) ([#2](https://github.com/lippistudio/seamwalk/issues/2)) ([a6e98a4](https://github.com/lippistudio/seamwalk/commit/a6e98a4661e00cfebc6b2a06b6626f02c4d31e17))

## [0.2.0](https://github.com/lippistudio/seamwalk/compare/v0.1.0...v0.2.0) (2026-12-09)


### Features

* Belegung reist mit, Monitore werden verfolgt, Zeigersperre mit Frist; kopfloser Prüflauf (O283) ([8b1ce80](https://github.com/lippistudio/seamwalk/commit/8b1ce80567b3739094404d11c8c6bae2b8bcbe5f))
* eigener Modus pro Übergang (auch gesperrt), Oberfläche nach sechs Prüfrunden geschliffen ([b5788f4](https://github.com/lippistudio/seamwalk/commit/b5788f4e35bcf2d3f46be50e7c4220fdee531d81))


### Bug Fixes

* Entkoppeln beendet offene Verbindungen, Besuche und Aufnahmen; Mikrofon nur vom Platz-Rechner ([#3](https://github.com/lippistudio/seamwalk/issues/3)) ([abd1af0](https://github.com/lippistudio/seamwalk/commit/abd1af0edccb7a7a2eb85619a8317bd872b3de81))

## 0.1.0 (2026-12-08)


### Features

* seamwalk 0.1.0 – erster öffentlicher Stand ([6c68368](https://github.com/lippistudio/seamwalk/commit/6c6836832691b9a2e0cc575e8f909fbbaccf3397))


### Miscellaneous Chores

* erste Version 0.1.0 ([d71745e](https://github.com/lippistudio/seamwalk/commit/d71745e0ebb2923633976dbc0977f2066212c9f8))
