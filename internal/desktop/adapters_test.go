package desktop

import (
	"testing"
)

func TestPreferMime(t *testing.T) {
	for name, tc := range map[string]struct {
		types []string
		want  string
	}{
		"Text vor Bild":        {[]string{"text/plain", "image/png"}, "text/plain"},
		"Tabellenzellen":       {[]string{"text/html", "text/plain;charset=utf-8", "image/png", "image/bmp"}, "text/plain;charset=utf-8"},
		"nur ein Bild":         {[]string{"image/png", "text/html"}, "image/png"},
		"Text mit Zeichensatz": {[]string{"text/plain", "text/plain;charset=utf-8"}, "text/plain;charset=utf-8"},
		"Pfadliste fällt weg":  {[]string{"text/uri-list", "text/plain"}, "text/plain"},
		"nur Pfadliste":        {[]string{"text/uri-list"}, ""},
		"interne Ziele fallen": {[]string{"TARGETS", "SAVE_TARGETS", "x-special/gnome-copied-files", "x-kde-foo"}, ""},
		"leer":                 {nil, ""},
		"anderes Bild":         {[]string{"text/html", "image/jpeg"}, "image/jpeg"},
	} {
		if got := PreferMime(tc.types); got != tc.want {
			t.Errorf("%s: PreferMime(%v) = %q, erwartet %q", name, tc.types, got, tc.want)
		}
	}
}

// Kopien aus Passwortverwaltern tragen x-kde-passwordManagerHint und werden nie geteilt.
func TestIsSecret(t *testing.T) {
	if !IsSecret([]string{"text/plain", "x-kde-passwordManagerHint"}) {
		t.Fatal("Passwortverwalter-Kopie nicht erkannt")
	}
	if !IsSecret([]string{" x-kde-passwordManagerHint \n"}) {
		t.Fatal("Leerraum um den Typ verwirrt die Erkennung")
	}
	if IsSecret([]string{"text/plain", "image/png", "x-kde-other"}) {
		t.Fatal("normale Kopie als geheim erkannt")
	}
}
