package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/tho/tscli/skills"
)

// SkillCmd prints, installs, or uninstalls the embedded agent skill.
type SkillCmd struct {
	Show      SkillShowCmd      `cmd:"" default:"1" help:"Print the agent skill to stdout."`
	Install   SkillInstallCmd   `cmd:"" help:"Install the agent skill into a directory."`
	Uninstall SkillUninstallCmd `cmd:"" help:"Remove an installed agent skill."`
}

// Help provides extended help for contextual --help output.
func (*SkillCmd) Help() string {
	return "The tscli agent skill is a SKILL.md with YAML front matter. " +
		"It covers what --help cannot: output processing, response formats, and how to interpret " +
		"network flow logs. The skill is compiled into the binary, so it always matches the installed CLI.\n\n" +
		"\"show\" prints it (bare \"tscli skill\" runs show). \"install\" writes it to " +
		"<dir>/tscli/SKILL.md, with ~/.agents/skills as the default dir. " +
		"Run install again after upgrading tscli to refresh it. \"uninstall\" removes it from the same dir."
}

// SkillShowCmd prints the embedded agent skill to stdout.
type SkillShowCmd struct{}

// Help provides extended help for contextual --help output.
func (*SkillShowCmd) Help() string {
	return "Prints the tscli agent skill (SKILL.md) to stdout."
}

// Run executes the skill show command.
func (*SkillShowCmd) Run(w io.Writer) error {
	if _, err := io.WriteString(w, skills.Tscli); err != nil {
		return fmt.Errorf("write skill: %w", err)
	}

	return nil
}

// SkillDir is the --dir flag shared by skill install and uninstall. Kong
// flattens it into each command.
type SkillDir struct {
	Dir string `default:"~/.agents/skills" help:"Skills directory that holds the skill in its tscli subdirectory." type:"path"`
}

// Help provides extended help for contextual --help output.
func (*SkillInstallCmd) Help() string {
	return "Writes the skill to <dir>/tscli/SKILL.md, creating missing directories and replacing an " +
		"existing file. Pass --dir to install for an agent that reads another directory, for example " +
		"--dir ~/.claude/skills for Claude Code."
}

// SkillInstallCmd writes the embedded agent skill into a skills directory.
type SkillInstallCmd struct {
	SkillDir
}

// Run executes the skill install command.
func (cmd *SkillInstallCmd) Run(ctx context.Context, logger *slog.Logger) error {
	target := cmd.skillPath()

	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return fmt.Errorf("create skill directory: %w", err)
	}

	if err := os.WriteFile(target, []byte(skills.Tscli), 0o600); err != nil {
		return fmt.Errorf("write skill: %w", err)
	}

	logger.InfoContext(ctx, "skill installed", slog.String("path", target))

	return nil
}

// Help provides extended help for contextual --help output.
func (*SkillUninstallCmd) Help() string {
	return "Always removes <dir>/tscli/SKILL.md. Removes the <dir>/tscli directory only when it is " +
		"then empty, so other files in it are kept. Succeeds when the skill is not installed. " +
		"Pass the same --dir used for install."
}

// SkillUninstallCmd removes the agent skill from a skills directory.
type SkillUninstallCmd struct {
	SkillDir
}

// Run executes the skill uninstall command.
func (cmd *SkillUninstallCmd) Run(ctx context.Context, logger *slog.Logger) error {
	target := cmd.skillPath()

	err := os.Remove(target)
	if errors.Is(err, fs.ErrNotExist) {
		logger.InfoContext(ctx, "skill not installed", slog.String("path", target))

		return nil
	}

	if err != nil {
		return fmt.Errorf("remove skill: %w", err)
	}

	// Keep the directory when it holds files tscli did not write.
	dir := filepath.Dir(target)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read skill directory: %w", err)
	}

	if len(entries) == 0 {
		if err := os.Remove(dir); err != nil {
			return fmt.Errorf("remove skill directory: %w", err)
		}
	}

	logger.InfoContext(ctx, "skill uninstalled", slog.String("path", target))

	return nil
}

// skillPath returns where the skill file lives under the skills directory.
func (d SkillDir) skillPath() string {
	return filepath.Join(d.Dir, "tscli", "SKILL.md")
}
