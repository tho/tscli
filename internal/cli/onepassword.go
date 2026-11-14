package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// opRefPrefix marks a credential value as a 1Password secret reference.
const opRefPrefix = "op://"

// commandError carries the trimmed stderr of a failed command as its message,
// so callers report what the command said instead of only its exit status.
type commandError struct {
	stderr string
	err    error
}

func (e *commandError) Error() string { return e.stderr }

func (e *commandError) Unwrap() error { return e.err }

// resolveCredential returns value unchanged unless it is an op:// reference,
// which it reads with "op read --no-newline". Errors name the variable and the
// reference, never the resolved value.
func resolveCredential(ctx context.Context, name, value string) (string, error) {
	if !strings.HasPrefix(value, opRefPrefix) {
		return value, nil
	}

	out, err := runCommand(ctx, "op", "read", "--no-newline", value)

	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("resolve %s from %s: the 1Password CLI (op) was not found in PATH: %w",
			name, value, err)
	case err != nil && ctx.Err() != nil:
		return "", fmt.Errorf("resolve %s from %s: %w", name, value, ctx.Err())
	case err != nil:
		return "", fmt.Errorf(`resolve %s from %s: %w: check 1Password with "op whoami" or sign in with "op signin"`,
			name, value, err)
	case len(out) == 0:
		return "", fmt.Errorf("resolve %s from %s: resolved to an empty value", name, value)
	}

	return string(out), nil
}

// runCommand runs name with args directly (no shell), returns its stdout, and
// folds the trimmed stderr of a non-zero exit into the error.
func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // argv form, no shell
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
				return nil, &commandError{stderr: stderr, err: err}
			}
		}

		return nil, fmt.Errorf("run %s: %w", name, err)
	}

	return out, nil
}
