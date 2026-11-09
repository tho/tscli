package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"golang.org/x/term"
	"tailscale.com/client/tailscale/v2"
)

// PolicyFileCmd manages the tailnet policy file (ACL).
type PolicyFileCmd struct {
	Get       GetPolicyFileCmd       `cmd:"" default:"1" help:"Get the policy file."`
	Raw       GetRawPolicyFileCmd    `cmd:"" help:"Get the raw policy file (HuJSON)."`
	Set       SetPolicyFileCmd       `cmd:"" help:"Set the policy file."`
	SetAndGet SetAndGetPolicyFileCmd `cmd:"" help:"Set policy file and return result." name:"set-and-get"`
	Validate  ValidatePolicyFileCmd  `cmd:"" help:"Validate a policy file."`
}

// Help provides extended help for contextual --help output.
func (*PolicyFileCmd) Help() string {
	return "The policy file is stored as HuJSON (JSON with comments and trailing commas). " +
		"\"get\" returns it parsed as plain JSON, \"raw\" returns the original HuJSON together with its " +
		"ETag, \"set\" and \"validate\" accept either format, and set-and-get accepts JSON only.\n\n" +
		"Typical workflow: fetch with \"raw\", extract the HuJSON string (jq -r .HuJSON) into a file, edit, " +
		"check with \"validate\", then apply with \"set\". " +
		"To avoid overwriting concurrent changes, pass the ETag (jq -r .ETag) from the \"raw\" response via --etag. " +
		"the write then fails with 412 Precondition Failed if the file changed in the meantime."
}

// GetPolicyFileCmd retrieves the parsed policy file.
type GetPolicyFileCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetPolicyFileCmd) Help() string {
	return "Returns the policy file (ACL) decoded into the policy sections tscli knows, as JSON. " +
		"Comments and trailing commas in HuJSON are stripped, sections the client does not model " +
		"(for example sshTests) are omitted, and no ETag is included. Use \"raw\" for the complete " +
		"file and its ETag."
}

// Run executes the get policy file command.
func (*GetPolicyFileCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	acl, err := client.PolicyFile().Get(ctx)
	if err != nil {
		return fmt.Errorf("get policy file: %w", err)
	}

	return OutputJSON(w, acl)
}

// GetRawPolicyFileCmd retrieves the raw policy file in HuJSON format.
type GetRawPolicyFileCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetRawPolicyFileCmd) Help() string {
	return "Returns the policy file in its original HuJSON format, preserving comments and trailing commas, " +
		"as an object with HuJSON and ETag fields. Use this to retrieve the file for editing."
}

// Run executes the get raw policy file command.
func (*GetRawPolicyFileCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	rawACL, err := client.PolicyFile().Raw(ctx)
	if err != nil {
		return fmt.Errorf("get raw policy file: %w", err)
	}

	return OutputJSON(w, rawACL)
}

// SetPolicyFileCmd sets the policy file.
type SetPolicyFileCmd struct {
	Confirm

	File string `help:"Policy file path (reads stdin if omitted or -)." short:"f"`
	ETag string `help:"ETag for concurrency control." name:"etag"`
}

// Help provides extended help for contextual --help output.
func (*SetPolicyFileCmd) Help() string {
	return "Replaces the entire policy file. " +
		"Accepts JSON or HuJSON from --file or stdin. " +
		"Pass --etag for optimistic concurrency control " +
		"(the write fails if the file was modified since the ETag was obtained). --etag ts-default " +
		"replaces the file only if it is still the untouched default. " +
		"The write is rejected if the file is invalid or any of its tests fail."
}

// Run executes the set policy file command.
func (cmd *SetPolicyFileCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	content, err := readFileOrStdin(cmd.File)
	if err != nil {
		return fmt.Errorf("read policy file: %w", err)
	}

	if err := cmd.confirm(ctx, "Set policy file?"); err != nil {
		return err
	}

	// Send the content verbatim as HuJSON; the API accepts plain JSON under that content type too.
	if err := client.PolicyFile().Set(ctx, string(content), cmd.ETag); err != nil {
		return fmt.Errorf("set policy file: %w", err)
	}

	logger.InfoContext(ctx, "policy file updated")

	return nil
}

// SetAndGetPolicyFileCmd sets and retrieves the policy file.
type SetAndGetPolicyFileCmd struct {
	Confirm

	File string `help:"Policy file path, JSON only (reads stdin if omitted or -)." short:"f"`
	ETag string `help:"ETag for concurrency control." name:"etag"`
}

// Help provides extended help for contextual --help output.
func (*SetAndGetPolicyFileCmd) Help() string {
	return "Sets the policy file and returns the parsed result in a single operation. " +
		"Only accepts JSON (not HuJSON), and only the policy fields this tool knows. An unknown key " +
		"at any level (for example sshTests or tests[].proto) is rejected so it cannot be silently " +
		"dropped from the live policy. " +
		"Use \"set\" to write a file verbatim. " +
		"Useful for verifying the applied policy matches expectations."
}

// Run executes the set and get policy file command.
func (cmd *SetAndGetPolicyFileCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	content, err := readFileOrStdin(cmd.File)
	if err != nil {
		return fmt.Errorf("read policy file: %w", err)
	}

	var acl tailscale.ACL
	if err = decodeStrict(content, &acl); err != nil {
		return fmt.Errorf("parse policy file as JSON: %w", err)
	}

	if ferr := cmd.confirm(ctx, "Set policy file?"); ferr != nil {
		return ferr
	}

	result, err := client.PolicyFile().SetAndGet(ctx, acl, cmd.ETag)
	if err != nil {
		return fmt.Errorf("set and get policy file: %w", err)
	}

	logger.InfoContext(ctx, "policy file updated")

	return OutputJSON(w, result)
}

// ValidatePolicyFileCmd validates a policy file without applying it.
type ValidatePolicyFileCmd struct {
	File string `help:"Policy file path (reads stdin if omitted or -)." short:"f"`
}

// Help provides extended help for contextual --help output.
func (*ValidatePolicyFileCmd) Help() string {
	return "Validates a policy file without applying it: checks that it parses and runs its tests. " +
		"Accepts JSON or HuJSON from --file or stdin. " +
		"Returns success if valid, or an error describing the problem if invalid."
}

// Run executes the validate policy file command.
func (cmd *ValidatePolicyFileCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	content, err := readFileOrStdin(cmd.File)
	if err != nil {
		return fmt.Errorf("read policy file: %w", err)
	}

	// Send the content verbatim as HuJSON; the API accepts plain JSON under that content type too.
	if err := client.PolicyFile().Validate(ctx, string(content)); err != nil {
		return fmt.Errorf("validate policy file: %w", err)
	}

	logger.InfoContext(ctx, "policy file is valid")

	return nil
}

func readFileOrStdin(filePath string) ([]byte, error) {
	if filePath == "" || filePath == "-" {
		if term.IsTerminal(int(os.Stdin.Fd())) {
			return nil, errors.New("no input: pipe data to stdin or use --file")
		}

		content, err := io.ReadAll(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("read from stdin: %w", err)
		}

		return nonEmpty(content, "stdin")
	}
	// G304: filePath comes from CLI flag; we only read and do not execute.
	content, err := os.ReadFile(filePath) //nolint:gosec // path from user flag, read-only
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	return nonEmpty(content, filePath)
}

// nonEmpty rejects an input document that is blank, so the user is told
// before the confirmation prompt rather than by the server afterwards.
func nonEmpty(content []byte, source string) ([]byte, error) {
	if len(bytes.TrimSpace(content)) == 0 {
		return nil, fmt.Errorf("empty input from %s", source)
	}

	return content, nil
}
