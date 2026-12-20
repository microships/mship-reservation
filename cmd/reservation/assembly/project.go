package assembly

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type manifest struct {
	Name, Version, MSA, Env string
	Format                  int
	Commands                map[string]string
}

func openProject(dir string) (*os.Root, manifest, error) {
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return nil, manifest{}, err
	}
	defer parent.Close()
	if info, err := parent.Lstat(".mship"); err != nil || !info.IsDir() {
		return nil, manifest{}, errors.New("expected .mship directory")
	}
	root, err := parent.OpenRoot(".mship")
	if err != nil {
		return nil, manifest{}, err
	}
	var m manifest
	if err := decode(root, "mship.toml", &m); err != nil {
		root.Close()
		return nil, manifest{}, err
	}
	if err := checkLayout(root, m); err != nil {
		root.Close()
		return nil, manifest{}, err
	}
	m.Env = cmp.Or(os.Getenv("MSA_ENV"), m.Env, "local")
	switch m.Env {
	case "local", "stage", "production":
		return root, m, nil
	default:
		root.Close()
		return nil, manifest{}, errors.New("MSA_ENV must be local, stage or production")
	}
}

// Public declarations must never follow a link into private inputs.
func readPublic(root *os.Root, path string) ([]byte, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil {
			return nil, err
		}
		if i < len(parts)-1 && !info.IsDir() || i == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("invalid public path %s", path)
		}
	}
	return root.ReadFile(path)
}

// The selected area owns its catalog. Keys can recur in the other area.
type area struct {
	ports    map[string]port
	adapters map[string]adapter
	plugs    map[string]map[string]string
}

func loadArea(root *os.Root, direction, env string) (area, error) {
	var a area
	base := "config/" + direction + "/"
	for _, file := range []struct {
		path string
		dst  any
	}{
		{"ports.toml", &a.ports},
		{"adapters.toml", &a.adapters},
		{"plugs/" + env + ".toml", &a.plugs},
	} {
		if err := decode(root, base+file.path, file.dst); err != nil {
			return area{}, err
		}
	}
	if len(a.ports) != len(a.plugs) {
		return area{}, fmt.Errorf("%s plugs differ from inventory", direction)
	}
	return a, nil
}

func checkLayout(root *os.Root, m manifest) error {
	if m.Name != "mship-reservation" || m.Version == "" || m.MSA != "0.4.0" || m.Format != 3 {
		return errors.New("expected mship-reservation with MSA 0.4.0 and format 3")
	}
	for _, legacy := range []string{"configs", "env", "mua.toml", "variables/prod.env", "config/entry/plugs/prod.toml", "config/exit/plugs/prod.toml"} {
		if _, err := root.Lstat(legacy); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("incompatible .mship/%s", legacy)
		}
	}
	return nil
}

func decode(root *os.Root, path string, target any) error {
	data, err := readPublic(root, path)
	if err != nil {
		return err
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(target); err != nil {
		return fmt.Errorf("invalid .mship/%s", path)
	}
	return nil
}
