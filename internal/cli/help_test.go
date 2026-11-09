package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tho/tscli/skills"
)

// yesHelp is the standard help phrase of the --yes flag on every mutation.
const yesHelp = "Skip the confirmation prompt (required when stdin is not a terminal)."

// TestEveryCommandHasDetail enforces the convention that every visible command
// group and subcommand provides a Help() method, so that --help alone is enough
// to learn the tool.
func TestEveryCommandHasDetail(t *testing.T) {
	t.Parallel()

	k, err := kong.New(&CLI{}, options(context.Background())...)
	require.NoError(t, err)

	var walk func(node *kong.Node)

	walk = func(node *kong.Node) {
		for _, child := range node.Children {
			if child.Hidden {
				continue
			}

			assert.NotEmpty(t, child.Help, "%s: missing help tag", child.Path())
			assert.NotEmpty(t, child.Detail, "%s: missing Help() method", child.Path())
			assertPlainPunctuation(t, child.Path(), child.Help)
			assertPlainPunctuation(t, child.Path(), child.Detail)

			assertFlagsAndArgsDocumented(t, child)
			walk(child)
		}
	}

	assertPlainPunctuation(t, "tscli", k.Model.Detail)
	assertFlagsAndArgsDocumented(t, k.Model.Node)
	walk(k.Model.Node)
}

// assertFlagsAndArgsDocumented checks every visible flag and positional
// argument of node for a help phrase, and that --yes uses the one phrase
// AGENTS.md prescribes.
func assertFlagsAndArgsDocumented(t *testing.T, node *kong.Node) {
	t.Helper()

	for _, flag := range node.Flags {
		if flag.Hidden {
			continue
		}

		where := node.Path() + " --" + flag.Name
		assert.NotEmpty(t, flag.Help, "%s: missing flag help", where)
		assertPlainPunctuation(t, where, flag.Help)

		if flag.Name == "yes" {
			assert.Equal(t, yesHelp, flag.Help, "%s: --yes help must be the standard phrase", where)
		}
	}

	for _, arg := range node.Positional {
		where := node.Path() + " <" + arg.Name + ">"
		assert.NotEmpty(t, arg.Help, "%s: missing argument help", where)
		assertPlainPunctuation(t, where, arg.Help)
	}
}

// assertPlainPunctuation enforces the AGENTS.md prose rule: help text uses
// periods, commas, colons, or parentheses, never a semicolon or an em or en
// dash.
func assertPlainPunctuation(t *testing.T, where, text string) {
	t.Helper()

	assert.NotContains(t, text, "\u2014", "%s: em dash in help text", where)
	assert.NotContains(t, text, "\u2013", "%s: en dash in help text", where)
	assert.NotContains(t, text, ";", "%s: semicolon in help text", where)
}

// TestEveryMutationHasYes enforces the --yes decision in AGENTS.md: every
// mutation offers --yes and no read does. A command that matches no
// commandKinds entry fails, so a new verb must be classified before it ships,
// and an entry that matches no command fails, so the walk cannot silently
// skip a group.
func TestEveryMutationHasYes(t *testing.T) {
	t.Parallel()

	k, err := kong.New(&CLI{}, options(context.Background())...)
	require.NoError(t, err)

	kinds := commandKinds()
	used := map[string]bool{}

	for _, leaf := range k.Model.Leaves(true) {
		// skill install and uninstall only touch a local file, so the skill
		// group is outside the --yes rule.
		if leaf.Parent != nil && leaf.Parent.Name == "skill" {
			continue
		}

		key := commandKindKey(kinds, leaf.Name)

		isMutation, ok := kinds[key]
		if !assert.True(t, ok, "%s: add the command to commandKinds as a mutation or a read", leaf.Path()) {
			continue
		}

		used[key] = true
		yes := findFlag(leaf, "yes")

		if !isMutation {
			assert.Nil(t, yes, "%s: read-only command must not offer --yes", leaf.Path())

			continue
		}

		if assert.NotNil(t, yes, "%s: mutating command must offer --yes", leaf.Path()) {
			assert.False(t, yes.Hidden, "%s: --yes must be visible", leaf.Path())
			assert.Equal(t, yesHelp, yes.Help, "%s: --yes help must be the standard phrase", leaf.Path())
		}
	}

	for key := range kinds {
		assert.True(t, used[key], "commandKinds entry %q matches no command", key)
	}
}

// commandKinds classifies every leaf command by its name, or by the first
// word of a hyphenated name: true for a mutation, which must offer --yes, and
// false for a read, which must not.
func commandKinds() map[string]bool {
	return map[string]bool{
		"create": true,
		"delete": true,
		"rotate": true,
		"set":    true,
		"test":   true,
		"update": true,

		"get":      false,
		"list":     false,
		"raw":      false,
		"validate": false,

		// Getters named after the resource they return.
		"configuration":      false,
		"nameservers":        false,
		"posture-attributes": false,
		"preferences":        false,
		"search-paths":       false,
		"split-dns":          false,
		"subnet-routes":      false,
	}
}

// commandKindKey returns the commandKinds key for a command name: the full
// name when it is listed, else its first hyphen-separated word.
func commandKindKey(kinds map[string]bool, name string) string {
	if _, ok := kinds[name]; ok {
		return name
	}

	verb, _, _ := strings.Cut(name, "-")

	return verb
}

// findFlag returns the flag named name declared on node, or nil.
func findFlag(node *kong.Node, name string) *kong.Flag {
	for _, flag := range node.Flags {
		if flag.Name == name {
			return flag
		}
	}

	return nil
}

func TestSkillShowCmd(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	require.NoError(t, (&SkillShowCmd{}).Run(&buf))

	out := buf.String()
	assert.True(t, strings.HasPrefix(out, "---\nname: tscli\ndescription: "), "skill must start with YAML front matter")
	assert.Contains(t, out, "\n---\n\n# tscli\n")
	assert.Contains(t, out, "## Reference: network flow logs")
}

func TestSkillInstallCmd(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		existing string // content already at the target, empty for none
	}{
		"creates missing directories": {},
		"replaces an existing file":   {existing: "stale"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "skills")
			target := filepath.Join(dir, "tscli", "SKILL.md")

			if tt.existing != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o750))
				require.NoError(t, os.WriteFile(target, []byte(tt.existing), 0o600))
			}

			var logs bytes.Buffer

			logger := slog.New(slog.NewTextHandler(&logs, nil))
			require.NoError(t, (&SkillInstallCmd{Dir: dir}).Run(t.Context(), logger))

			got, err := os.ReadFile(target) //nolint:gosec // target is under t.TempDir()
			require.NoError(t, err)
			assert.Equal(t, skills.Tscli, string(got))
			assert.Contains(t, logs.String(), "path="+target)
		})
	}
}

func TestSkillUninstallCmd(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		install  bool   // run install first
		extra    string // another file in the tscli directory, empty for none
		wantDir  bool   // tscli directory still exists afterwards
		wantLogs string
	}{
		"removes the skill and its empty directory": {install: true, wantLogs: "skill uninstalled"},
		"keeps a directory with other files": {
			install: true, extra: "notes.md", wantDir: true, wantLogs: "skill uninstalled",
		},
		"succeeds when not installed": {wantLogs: "skill not installed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := SkillDir{Dir: filepath.Join(t.TempDir(), "skills")}
			skillDir := filepath.Dir(dir.skillPath())

			var logs bytes.Buffer

			logger := slog.New(slog.NewTextHandler(&logs, nil))

			if tt.install {
				require.NoError(t, (&SkillInstallCmd{SkillDir: dir}).Run(t.Context(), logger))
			}

			if tt.extra != "" {
				require.NoError(t, os.WriteFile(filepath.Join(skillDir, tt.extra), []byte("x"), 0o600))
			}

			require.NoError(t, (&SkillUninstallCmd{SkillDir: dir}).Run(t.Context(), logger))

			assert.NoFileExists(t, dir.skillPath())

			if tt.wantDir {
				assert.DirExists(t, skillDir)
			} else {
				assert.NoDirExists(t, skillDir)
			}

			assert.Contains(t, logs.String(), tt.wantLogs)
		})
	}
}
