package config

import (
	"os"
	"regexp"
	"testing"
)

// .env.example is where someone finds out what can be set, so it must list every setting the program reads.
func TestEnvExampleListsEverySetting(t *testing.T) {
	source, err := os.ReadFile("config.go")
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}

	names := regexp.MustCompile(`settings\.\w+\("([A-Z_]+)"`).FindAllStringSubmatch(string(source), -1)
	if len(names) < 15 {
		t.Fatalf("found only %d settings in config.go; the pattern needs updating", len(names))
	}
	for _, match := range names {
		name := match[1]
		if !regexp.MustCompile(`(?m)^#?\s*` + name + `=`).Match(example) {
			t.Errorf(".env.example does not list %s", name)
		}
	}
}
