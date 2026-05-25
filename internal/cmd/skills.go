package cmd

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// skills_assets/<skill-name>/SKILL.md
// Kept in sync with .agents/skills/<name>/SKILL.md via `make sync-skills`.
//
//go:embed skills_assets
var bundledSkillsFS embed.FS

const bundledSkillsRoot = "skills_assets"

// claudeSkillsDir returns the default Claude Code skills directory.
// Honors CLAUDE_SKILLS_DIR override (used in tests and by power users
// who want a per-project install).
func claudeSkillsDir() (string, error) {
	if v := os.Getenv("CLAUDE_SKILLS_DIR"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "skills"), nil
}

// listBundledSkills walks the embedded FS and returns one entry per
// top-level skill directory under skills_assets/.
type bundledSkill struct {
	Name        string `json:"name"`
	Path        string `json:"path"`         // path inside the embed FS
	Description string `json:"description"`  // parsed from frontmatter when available
}

func listBundledSkills() ([]bundledSkill, error) {
	entries, err := fs.ReadDir(bundledSkillsFS, bundledSkillsRoot)
	if err != nil {
		return nil, fmt.Errorf("read embedded skills: %w", err)
	}
	out := make([]bundledSkill, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skillName := e.Name()
		skillPath := filepath.Join(bundledSkillsRoot, skillName, "SKILL.md")
		content, err := bundledSkillsFS.ReadFile(skillPath)
		if err != nil {
			// Skip dirs without a SKILL.md
			continue
		}
		out = append(out, bundledSkill{
			Name:        skillName,
			Path:        skillPath,
			Description: parseDescription(string(content)),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// parseDescription pulls the `description:` field from a SKILL.md YAML
// frontmatter block. Returns empty string if no frontmatter is present.
func parseDescription(content string) string {
	if !strings.HasPrefix(content, "---") {
		return ""
	}
	body := strings.TrimPrefix(content, "---")
	idx := strings.Index(body, "\n---")
	if idx < 0 {
		return ""
	}
	frontmatter := body[:idx]
	// Look for `description:` — supports both single-line and folded (>) form.
	lines := strings.Split(frontmatter, "\n")
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if !strings.HasPrefix(trimmed, "description:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
		// YAML block scalars: `description: >`, `>-`, `>+`, `|`, `|-`, `|+`
		// — all mean "collect indented continuation". Strip/keep on the
		// trailing newline isn't relevant for our single-string use.
		if rest == "" || rest == ">" || rest == ">-" || rest == ">+" ||
			rest == "|" || rest == "|-" || rest == "|+" {
			collected := []string{}
			for j := i + 1; j < len(lines); j++ {
				ln2 := lines[j]
				if !strings.HasPrefix(ln2, " ") && !strings.HasPrefix(ln2, "\t") {
					break
				}
				collected = append(collected, strings.TrimSpace(ln2))
			}
			return strings.Join(collected, " ")
		}
		return strings.Trim(rest, `"'`)
	}
	return ""
}

// ─────────────────────────── commands ───────────────────────────

var skillsCmd = &cobra.Command{
	Use:   "skills",
	Short: "Manage Claude Code skills bundled with the CLI",
	Long: `Install or list Claude Code Agent Skills bundled with the alpaca CLI.

Skills are small markdown files (SKILL.md) that document how an AI coding
agent should use this CLI. They live in ~/.claude/skills/<name>/ by default.
The Anthropic skills format is described at:
https://docs.claude.com/en/docs/claude-code/skills.

The default destination is ~/.claude/skills (override with --dest or the
CLAUDE_SKILLS_DIR env var).`,
}

var skillsInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install bundled Claude Code skills",
	Long: `Install the SKILL.md files bundled with this CLI into the Claude Code
skills directory. By default, installs to ~/.claude/skills/<skill-name>/.
Existing files are skipped unless --force is set.`,
	Example: `  alpaca skills install
  alpaca skills install --force
  alpaca skills install --dest ./.claude/skills           # project-scoped
  alpaca skills install --name alpaca-cli                  # only this one`,
	RunE: func(cmd *cobra.Command, args []string) error {
		force, _ := cmd.Flags().GetBool("force")
		dest, _ := cmd.Flags().GetString("dest")
		only, _ := cmd.Flags().GetString("name")

		if dest == "" {
			d, err := claudeSkillsDir()
			if err != nil {
				return fmt.Errorf("resolve default skills dir: %w", err)
			}
			dest = d
		}

		skills, err := listBundledSkills()
		if err != nil {
			return err
		}

		type result struct {
			Name    string `json:"name"`
			Path    string `json:"path"`
			Action  string `json:"action"`  // "installed" | "skipped_exists" | "overwritten"
			Message string `json:"message,omitempty"`
		}
		results := []result{}

		for _, s := range skills {
			if only != "" && s.Name != only {
				continue
			}
			content, err := bundledSkillsFS.ReadFile(s.Path)
			if err != nil {
				return fmt.Errorf("read embedded %s: %w", s.Path, err)
			}
			outDir := filepath.Join(dest, s.Name)
			outFile := filepath.Join(outDir, "SKILL.md")

			if _, err := os.Stat(outFile); err == nil && !force {
				results = append(results, result{
					Name: s.Name, Path: outFile, Action: "skipped_exists",
					Message: "exists; use --force to overwrite",
				})
				continue
			}
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", outDir, err)
			}
			action := "installed"
			if _, err := os.Stat(outFile); err == nil {
				action = "overwritten"
			}
			if err := os.WriteFile(outFile, content, 0o644); err != nil {
				return fmt.Errorf("write %s: %w", outFile, err)
			}
			results = append(results, result{Name: s.Name, Path: outFile, Action: action})
		}

		if only != "" && len(results) == 0 {
			return fmt.Errorf("no bundled skill named %q (run `alpaca skills list` to see options)", only)
		}

		// Output JSON for agent consumption (matches the rest of the CLI's contract).
		out := struct {
			Destination string   `json:"destination"`
			Results     []result `json:"results"`
		}{Destination: dest, Results: results}
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	},
}

var skillsListCmd = &cobra.Command{
	Use:     "list",
	Short:   "List skills bundled with the CLI",
	Example: `  alpaca skills list`,
	RunE: func(cmd *cobra.Command, args []string) error {
		skills, err := listBundledSkills()
		if err != nil {
			return err
		}
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(skills)
	},
}

func init() {
	skillsInstallCmd.Flags().Bool("force", false, "Overwrite existing SKILL.md files")
	skillsInstallCmd.Flags().String("dest", "", "Destination directory (default: ~/.claude/skills, or CLAUDE_SKILLS_DIR env)")
	skillsInstallCmd.Flags().String("name", "", "Install only the named skill (default: all bundled)")

	skillsCmd.AddCommand(skillsInstallCmd)
	skillsCmd.AddCommand(skillsListCmd)
}
