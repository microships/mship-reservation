// Package assembly reads Reservation's public engine settings at startup.
package assembly

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/microships/mship-reservation/internal/core"
)

// LoadSTC resolves settings once for the selected deployment. The caller
// passes the resulting value to app.Commands, never an environment reader.
func LoadSTC(projectDir string) (core.STC, error) {
	root, m, err := openProject(projectDir)
	if err != nil {
		return core.STC{}, err
	}
	defer root.Close()
	return loadSTC(root, m.Env)
}

func loadSTC(root *os.Root, env string) (core.STC, error) {
	file := "env/" + env + ".env"
	data, err := readPublic(root, file)
	if err != nil {
		return core.STC{}, err
	}
	settings, err := parseSettings(string(data))
	if err != nil {
		return core.STC{}, fmt.Errorf("%s: %w", file, err)
	}
	proposal, err := duration("STC_PROPOSAL", settings["STC_PROPOSAL"])
	if err != nil {
		return core.STC{}, err
	}
	confirmed, err := duration("STC_CONFIRMED", settings["STC_CONFIRMED"])
	if err != nil {
		return core.STC{}, err
	}
	return core.STC{ProposalWindow: proposal, ConfirmationLead: confirmed}, nil
}

// Only public engine settings are allowed. Never export file values to the process.
func parseSettings(data string) (map[string]string, error) {
	values := make(map[string]string, 2)
	for i, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || (key != "STC_PROPOSAL" && key != "STC_CONFIRMED") {
			return nil, fmt.Errorf("line %d: expected STC_PROPOSAL or STC_CONFIRMED assignment", i+1)
		}
		if _, exists := values[key]; exists {
			return nil, fmt.Errorf("line %d: duplicate %s", i+1, key)
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values, nil
}

func duration(key, value string) (time.Duration, error) {
	if override, ok := os.LookupEnv(key); ok {
		value = override
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s must be a nonnegative duration such as 24h", key)
	}
	return d, nil
}
