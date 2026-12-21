package desktop

import (
	"strings"
	"testing"
)

func TestPreferMime(t *testing.T) {
	for name, tc := range map[string]struct {
		types []string
		want  string
	}{
		"text before image":        {[]string{"text/plain", "image/png"}, "text/plain"},
		"table cells":              {[]string{"text/html", "text/plain;charset=utf-8", "image/png", "image/bmp"}, "text/plain;charset=utf-8"},
		"only an image":            {[]string{"image/png", "text/html"}, "image/png"},
		"text with charset":        {[]string{"text/plain", "text/plain;charset=utf-8"}, "text/plain;charset=utf-8"},
		"path list is dropped":     {[]string{"text/uri-list", "text/plain"}, "text/plain"},
		"only a path list":         {[]string{"text/uri-list"}, ""},
		"internal targets dropped": {[]string{"TARGETS", "SAVE_TARGETS", "x-special/gnome-copied-files", "x-kde-foo"}, ""},
		"empty":                    {nil, ""},
		"other image":              {[]string{"text/html", "image/jpeg"}, "image/jpeg"},
		"file list from GNOME":     {[]string{"x-special/gnome-copied-files", "application/x-kde-cutselection"}, ""},
		"only an application type": {[]string{"application/octet-stream"}, ""},
	} {
		if got := PreferMime(tc.types); got != tc.want {
			t.Errorf("%s: PreferMime(%v) = %q, want %q", name, tc.types, got, tc.want)
		}
	}
}

// Copies from password managers carry x-kde-passwordManagerHint and are never shared.
func TestIsSecret(t *testing.T) {
	if !IsSecret([]string{"text/plain", "x-kde-passwordManagerHint"}) {
		t.Fatal("password manager copy not recognized")
	}
	if !IsSecret([]string{" x-kde-passwordManagerHint \n"}) {
		t.Fatal("whitespace around the type confuses the check")
	}
	if IsSecret([]string{"text/plain", "image/png", "x-kde-other"}) {
		t.Fatal("ordinary copy taken as secret")
	}
}

// Only text and images are carried, never file lists or types that are not a valid MIME type.
func TestTransferable(t *testing.T) {
	for typ, want := range map[string]bool{
		"text/plain":                       true,
		"text/plain;charset=utf-8":         true,
		"text/html":                        true,
		"image/png":                        true,
		"text/uri-list":                    false,
		"x-special/gnome-copied-files":     false,
		"application/x-kde-cutselection":   false,
		"x-kde-passwordManagerHint":        false,
		"TARGETS":                          false,
		"":                                 false,
		"text/plain\nx":                    false,
		"text/" + strings.Repeat("a", 300): false,
	} {
		if got := Transferable(typ); got != want {
			t.Errorf("Transferable(%q) = %v, want %v", typ, got, want)
		}
	}
}
