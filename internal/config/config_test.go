package config

import "testing"

// Validate refuses values that would quietly turn a feature off (the GUI shows the error on save).
func TestValidateRejectsBreakingValues(t *testing.T) {
	ok := Default("machine-a")
	if err := ok.Validate(); err != nil {
		t.Fatalf("default invalid: %v", err)
	}
	for name, mod := range map[string]func(*Config){
		"copy 0":             func(c *Config) { c.ClipMaxBytes = 0 },
		"copy under 1 MB":    func(c *Config) { c.ClipMaxBytes = MinClipBytes - 1 },
		"language nonsense":  func(c *Config) { c.Dictation.Lang = "klingon-and-far-too-long" },
		"language uppercase": func(c *Config) { c.Dictation.Lang = "DE" },
		"ports equal":        func(c *Config) { c.PairPort = c.Port },
	} {
		c := ok
		mod(&c)
		if c.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, l := range []string{"", "auto", "de", "en", "yue"} {
		c := ok
		c.Dictation.Lang = l
		if err := c.Validate(); err != nil {
			t.Errorf("language %q refused: %v", l, err)
		}
	}
}

// A cleared language (detect automatically) stays empty after save and load, instead of becoming the default de
// (finding of FuzzLoad, testdata/fuzz/FuzzLoad/86507803bfee3824).
func TestEmptyLanguageSurvivesSave(t *testing.T) {
	dir := t.TempDir()
	c := Default("machine-a")
	c.Dictation.Lang = ""
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Dictation.Lang != "" {
		t.Fatalf("language after save %q, want empty", got.Dictation.Lang)
	}
}
