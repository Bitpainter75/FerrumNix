package main

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// Beenden dauert bis zu 10 Sekunden für offene Anfragen und 30 Sekunden für Borg (main.go); Docker
// wartet ohne Angabe nur 10 Sekunden und bricht dann hart ab.
func TestComposeGracePeriod(t *testing.T) {
	re := regexp.MustCompile(`(?m)^    stop_grace_period: (\d+)s$`)
	for _, name := range []string{"docker-compose.yml", "docker-compose.synology.yml"} {
		b, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		m := re.FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s: no stop_grace_period", name)
		}
		if n, _ := strconv.Atoi(string(m[1])); n < 45 {
			t.Fatalf("%s: %d seconds", name, n)
		}
	}
}
