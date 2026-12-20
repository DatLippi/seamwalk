# Changelog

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
