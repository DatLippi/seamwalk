package config

import "testing"

// Werte, die eine Funktion still abschalten würden, weist Validate ab (GUI zeigt den Fehler beim Speichern).
func TestValidateRejectsBreakingValues(t *testing.T) {
	ok := Default("rechner-a")
	if err := ok.Validate(); err != nil {
		t.Fatalf("Vorgabe ungültig: %v", err)
	}
	for name, mod := range map[string]func(*Config){
		"Kopie 0":            func(c *Config) { c.ClipMaxBytes = 0 },
		"Kopie unter 1 MB":   func(c *Config) { c.ClipMaxBytes = MinClipBytes - 1 },
		"Sprache Unsinn":     func(c *Config) { c.Dictation.Lang = "klingonisch-und-viel-zu-lang" },
		"Sprache Großbuchst": func(c *Config) { c.Dictation.Lang = "DE" },
		"Ports gleich":       func(c *Config) { c.PairPort = c.Port },
	} {
		c := ok
		mod(&c)
		if c.Validate() == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
	for _, l := range []string{"", "auto", "de", "en", "yue"} {
		c := ok
		c.Dictation.Lang = l
		if err := c.Validate(); err != nil {
			t.Errorf("Sprache %q abgewiesen: %v", l, err)
		}
	}
}

// Eine geleerte Sprache (automatisch erkennen) bleibt nach Speichern und Laden leer, statt zur Vorgabe de zu werden
// (Fund von FuzzLoad, testdata/fuzz/FuzzLoad/86507803bfee3824).
func TestEmptyLanguageSurvivesSave(t *testing.T) {
	dir := t.TempDir()
	c := Default("rechner-a")
	c.Dictation.Lang = ""
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Dictation.Lang != "" {
		t.Fatalf("Sprache nach Speichern %q, erwartet leer", got.Dictation.Lang)
	}
}
