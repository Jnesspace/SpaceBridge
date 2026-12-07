package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jnesspace/spacebridge/pkg/config"
)

func TestGenerateOmitsDestinationCredentials(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "manifest.json")
	const manifest = `{"contexts":[{"id":"common","space":"root","config":[
        {"id":"PASSWORD","type":"ENVIRONMENT_VARIABLE","value":"fixture-write-only-value","writeOnly":true}
    ]}]}`
	if err := os.WriteFile(input, []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DESTINATION_SPACELIFT_URL", "https://destination.example.invalid")
	t.Setenv("DESTINATION_SPACELIFT_KEY_ID", "fixture-key-id")
	t.Setenv("DESTINATION_SPACELIFT_SECRET_KEY", "fixture-key-secret")
	previous := cfg
	t.Cleanup(func() { cfg = previous })
	var err error
	cfg, err = config.LoadFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []string{"spaces", "flat"} {
		t.Run(layout, func(t *testing.T) {
			output := filepath.Join(dir, layout)
			cmd := newGenerateCmd()
			cmd.SetArgs([]string{"-m", input, "-o", output, "--layout", layout})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			err := filepath.WalkDir(output, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				for _, secret := range []string{cfg.Destination.SecretKey, cfg.Destination.KeyID, "fixture-write-only-value"} {
					if bytes.Contains(data, []byte(secret)) {
						t.Errorf("%s includes a credential or write-only value", path)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
