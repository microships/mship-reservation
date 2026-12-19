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
	m.Env = cmp.Or(os.Getenv("MSA_ENV"), m.Env, "local")
	switch m.Env {
	case "local", "stage", "prod":
		return root, m, nil
	default:
		root.Close()
		return nil, manifest{}, errors.New("MSA_ENV must be local, stage or prod")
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
