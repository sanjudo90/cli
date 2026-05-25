package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListBundledSkills(t *testing.T) {
	skills, err := listBundledSkills()
	if err != nil {
		t.Fatalf("listBundledSkills: %v", err)
	}
	if len(skills) == 0 {
		t.Fatal("expected at least one bundled skill, got 0")
	}
	// The alpaca-cli skill is the main one; verify it's bundled.
	found := false
	for _, s := range skills {
		if s.Name == "alpaca-cli" {
			found = true
			if s.Description == "" {
				t.Error("alpaca-cli skill missing description (frontmatter parse failed?)")
			}
		}
	}
	if !found {
		t.Errorf("expected to find alpaca-cli skill among %v", skills)
	}
}

func TestParseDescription(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name: "single line",
			content: `---
name: foo
description: A short one-liner.
---
body
`,
			want: "A short one-liner.",
		},
		{
			name: "folded multi-line",
			content: `---
name: foo
description: >
  Line one of the description.
  Line two continues.
other: value
---
body
`,
			want: "Line one of the description. Line two continues.",
		},
		{
			name: "no frontmatter",
			content: `# Just a markdown
no metadata.
`,
			want: "",
		},
		{
			name: "frontmatter without description",
			content: `---
name: foo
---
body
`,
			want: "",
		},
		{
			name: "quoted",
			content: `---
description: "with quotes"
---
`,
			want: "with quotes",
		},
		{
			name: "folded strip variant",
			content: `---
description: >-
  Line one continues here.
  Line two as well.
---
`,
			want: "Line one continues here. Line two as well.",
		},
		{
			name: "literal block",
			content: `---
description: |
  Literal one.
  Literal two.
---
`,
			want: "Literal one. Literal two.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseDescription(tc.content)
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSkillsInstallToTempDir(t *testing.T) {
	dest := t.TempDir()
	t.Setenv("CLAUDE_SKILLS_DIR", dest)

	buf := &bytes.Buffer{}
	cmd := skillsInstallCmd
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	// Reset flag values between invocations
	if err := cmd.Flags().Set("force", "false"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("dest", ""); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("name", ""); err != nil {
		t.Fatal(err)
	}

	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("install: %v", err)
	}

	// Check the file landed
	alpacaPath := filepath.Join(dest, "alpaca-cli", "SKILL.md")
	if _, err := os.Stat(alpacaPath); err != nil {
		t.Fatalf("expected %s to exist: %v", alpacaPath, err)
	}
	content, err := os.ReadFile(alpacaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "alpaca-cli") {
		t.Errorf("installed file doesn't look like the SKILL.md")
	}

	// Output should be JSON
	var out struct {
		Destination string `json:"destination"`
		Results     []struct {
			Name   string `json:"name"`
			Action string `json:"action"`
		} `json:"results"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, buf.String())
	}
	if out.Destination != dest {
		t.Errorf("destination mismatch: %s vs %s", out.Destination, dest)
	}
	if len(out.Results) == 0 {
		t.Error("no results in output")
	}
}

func TestSkillsInstallSkipsExisting(t *testing.T) {
	dest := t.TempDir()
	t.Setenv("CLAUDE_SKILLS_DIR", dest)

	// First install
	cmd := skillsInstallCmd
	for _, f := range []string{"force", "dest", "name"} {
		_ = cmd.Flags().Set(f, "")
	}
	cmd.SetOut(&bytes.Buffer{})
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}

	// Second install — should skip
	buf := &bytes.Buffer{}
	cmd.SetOut(buf)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "skipped_exists") {
		t.Errorf("expected skipped_exists in second install output, got:\n%s", buf.String())
	}
}

func TestSkillsInstallForceOverwrites(t *testing.T) {
	dest := t.TempDir()
	t.Setenv("CLAUDE_SKILLS_DIR", dest)

	cmd := skillsInstallCmd
	for _, f := range []string{"force", "dest", "name"} {
		_ = cmd.Flags().Set(f, "")
	}
	cmd.SetOut(&bytes.Buffer{})
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}

	// Tamper with the file so we can detect overwrite
	tamperPath := filepath.Join(dest, "alpaca-cli", "SKILL.md")
	if err := os.WriteFile(tamperPath, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Install with --force
	_ = cmd.Flags().Set("force", "true")
	cmd.SetOut(&bytes.Buffer{})
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(tamperPath)
	if string(content) == "tampered" {
		t.Error("--force did not overwrite the tampered file")
	}
}

func TestSkillsInstallNameFilter(t *testing.T) {
	dest := t.TempDir()
	t.Setenv("CLAUDE_SKILLS_DIR", dest)

	cmd := skillsInstallCmd
	_ = cmd.Flags().Set("force", "false")
	_ = cmd.Flags().Set("dest", "")
	_ = cmd.Flags().Set("name", "alpaca-cli")
	cmd.SetOut(&bytes.Buffer{})
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dest, "alpaca-cli", "SKILL.md")); err != nil {
		t.Errorf("alpaca-cli should have been installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "alpaca-cli-regenerate", "SKILL.md")); err == nil {
		t.Errorf("alpaca-cli-regenerate should NOT have been installed when --name filters")
	}

	// Now try a name that doesn't exist
	_ = cmd.Flags().Set("name", "does-not-exist")
	cmd.SetOut(&bytes.Buffer{})
	if err := cmd.RunE(cmd, nil); err == nil {
		t.Error("expected error for non-existent skill name")
	}
}
