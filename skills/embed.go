// Package skills embeds the agent skill shipped with tscli.
//
// The skill lives in tscli/SKILL.md so that skill installers can pick it up
// straight from the repository, and it is compiled into the binary so that
// "tscli skill" prints the version matching the installed CLI.
package skills

import _ "embed"

// Tscli is the content of tscli/SKILL.md.
//
//go:embed tscli/SKILL.md
var Tscli string
