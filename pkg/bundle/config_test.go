package bundle

import (
	"slices"
	"strings"
	"testing"
)

func TestReadValidConfig(t *testing.T) {

	cfg, err := Read(strings.NewReader(`
repo: 12345.dkr.ecr.ap-southeast-2.amazonaws.com/acme/bundle
encryption:
  sops:
    kms_key: arn:aws:kms:ap-southeast-2:12345:alias/SOPS
    age_keys:
      - age1abc
      - age1def
    encryption_context: Appliance:true,ApplianceName:control
pull:
  destDir: /var/lib/manifests
  versionFile: /etc/appliance-conf/version
  watchInterval: 15s
`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Repo != "12345.dkr.ecr.ap-southeast-2.amazonaws.com/acme/bundle" {
		t.Errorf("unexpected repo: %s", cfg.Repo)
	}
	if !cfg.EncryptionEnabled() {
		t.Error("expected encryption enabled")
	}
	if got := cfg.Encryption.Sops.EncryptionContext; got != "Appliance:true,ApplianceName:control" {
		t.Errorf("unexpected encryption context: %s", got)
	}
	if len(cfg.Encryption.Sops.AgeKeys) != 2 {
		t.Errorf("expected 2 age keys, got %v", cfg.Encryption.Sops.AgeKeys)
	}
	if cfg.Pull.DestDir != "/var/lib/manifests" ||
		cfg.Pull.VersionFile != "/etc/appliance-conf/version" ||
		cfg.Pull.WatchInterval != "15s" {
		t.Errorf("unexpected pull config: %+v", cfg.Pull)
	}
}

func TestReadConfigNoEncryption(t *testing.T) {

	cfg, err := Read(strings.NewReader("repo: registry.example.com/bundle\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.EncryptionEnabled() {
		t.Error("expected encryption disabled when block absent")
	}
	if args := cfg.SopsArgs(); args != nil {
		t.Errorf("expected nil sops args, got %v", args)
	}
}

func TestReadConfigErrors(t *testing.T) {

	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{"missing repo", "encryption:\n  sops:\n    kms_key: arn:xyz\n", "repo is required"},
		{"empty yaml", "", "repo is required"},
		{
			"encryption without keys",
			"repo: r\nencryption:\n  sops:\n    encryption_context: x\n",
			"at least one of kms_key or age_keys",
		},
		{"bad watch interval", "repo: r\npull:\n  watchInterval: soon\n", "not a valid duration"},
		{"unknown field", "repo: r\nbogus: true\n", "field bogus not found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {

			_, err := Read(strings.NewReader(tc.content))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestSopsArgs(t *testing.T) {

	tests := []struct {
		name string
		sops SopsConfig
		want []string
	}{
		{"kms only", SopsConfig{KMSKey: "arn:xyz"},
			[]string{"--kms", "arn:xyz"}},
		{"age only", SopsConfig{AgeKeys: []string{"age1abc"}},
			[]string{"--age", "age1abc"}},
		{
			"all",
			SopsConfig{
				KMSKey:            "arn:xyz",
				AgeKeys:           []string{"age1abc", "age1def"},
				EncryptionContext: "ctx",
			},
			[]string{
				"--kms",
				"arn:xyz",
				"--age",
				"age1abc",
				"--age",
				"age1def",
				"--encryption-context",
				"ctx",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {

			cfg := &Config{Repo: "r", Encryption: &EncryptionConfig{Sops: tc.sops}}
			got := cfg.SopsArgs()
			if !slices.Equal(got, tc.want) {
				t.Errorf("SopsArgs() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadFile(t *testing.T) {

	dir := t.TempDir()
	path := dir + "/.pnbapp-bundle.yaml"
	if err := writeFile(path, "repo: registry.example.com/bundle\n"); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Repo != "registry.example.com/bundle" {
		t.Errorf("unexpected repo: %s", cfg.Repo)
	}

	if _, err := ReadFile(dir + "/missing.yaml"); err == nil {
		t.Error("expected error for missing file")
	}
}
