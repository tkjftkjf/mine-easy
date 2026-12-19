package servers

import (
	"strings"
	"testing"
)

func TestModFileValidation(t *testing.T) {
	for _, name := range []string{"../server.properties", "/root.yml", "foo/../../file.json", "a/b/c.yml", "../foo.yml", "-f.json", "servercore/config.yml\n", "x;id.yml", "mod.jar", "a\\b.yml"} {
		if validateFile(ModFile{Path: name, Content: "{}"}) == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, f := range []ModFile{{Path: "x.yaml", Content: "enabled: ["}, {Path: "x.json", Content: "{"}, {Path: "x.toml", Content: "\x00"}, {Path: "x.properties", Content: strings.Repeat("a", maxFile+1)}} {
		if validateFile(f) == nil {
			t.Errorf("accepted invalid %s", f.Path)
		}
	}
	for _, name := range []string{"servercore/config.yml", "servercore/optimizations.yml", "lithium.properties", "foo-bar.json", "mod.json5", "mod.toml"} {
		if err := validateFile(ModFile{Path: name, Content: "{}"}); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestPendingFileSurvivesOtherEdits(t *testing.T) {
	s := settings{Config: Config{Type: "FABRIC"}, Started: true, Edits: map[string]fileEdit{"servercore/config.yml": {}}}
	s.stage(s.Config)
	if s.Pending == nil {
		t.Fatal("missing pending state")
	}
	c := s.target()
	c.Name = "new name"
	s.stage(c)
	if s.Pending == nil || s.Config.Name != c.Name {
		t.Fatal("rename lost file edit")
	}
}
