package cli //nolint:testpackage // testing the unexported 1Password resolver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fakeSecret = "tskey-fake-secret" //nolint:gosec // test fixture

func TestResolveCredential(t *testing.T) {
	const ref = "op://Personal/Tailscale/credential"

	tests := map[string]struct {
		value    string
		noOp     bool
		cancel   bool
		want     string
		wantRefs []string
		wantErr  []string
		wantIs   error
		wantExit bool
		wantNot  string
	}{
		"plain value is used as is": {
			value: "tskey-plain",
			want:  "tskey-plain",
		},
		"reference resolves": {
			value:    ref,
			want:     fakeSecret,
			wantRefs: []string{ref},
		},
		"op missing": {
			value:   ref,
			noOp:    true,
			wantErr: []string{"TSCLI_API_KEY", ref, "1Password CLI (op) was not found"},
			wantIs:  exec.ErrNotFound,
		},
		"op fails with its trimmed stderr": {
			value:    "op://Personal/Missing/credential",
			wantRefs: []string{"op://Personal/Missing/credential"},
			wantErr: []string{
				"TSCLI_API_KEY", "op://Personal/Missing/credential",
				"from op://Personal/Missing/credential: [ERROR] item not found: check", "op whoami", "op signin",
			},
			wantExit: true,
		},
		"op fails without stderr": {
			value:    silentRef,
			wantRefs: []string{silentRef},
			wantErr:  []string{"TSCLI_API_KEY", silentRef, "run op: exit status 1", "op whoami"},
			wantExit: true,
		},
		"canceled while op waits": {
			value:    slowRef,
			cancel:   true,
			wantRefs: []string{slowRef},
			wantErr:  []string{"TSCLI_API_KEY", slowRef},
			wantIs:   context.Canceled,
			wantNot:  "op whoami",
		},
		"empty result": {
			value:    emptyRef,
			wantRefs: []string{emptyRef},
			wantErr:  []string{"TSCLI_API_KEY", emptyRef, "resolved to an empty value"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			refs := func() []string { return nil }

			if tt.noOp {
				t.Setenv("PATH", t.TempDir())
			} else {
				refs = fakeOp(t, map[string]string{ref: fakeSecret, emptyRef: ""})
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if tt.cancel {
				go cancelWhenStarted(ctx, cancel, refs)
			}

			got, err := resolveCredential(ctx, "TSCLI_API_KEY", tt.value)
			assert.Equal(t, tt.wantRefs, refs(), "op runs as op read --no-newline <ref>, only for references")

			if tt.wantErr != nil {
				assert.Empty(t, got)
				assertResolveError(t, err, tt.wantErr, tt.wantIs, tt.wantNot)

				if tt.wantExit {
					require.ErrorAs(t, err, new(*exec.ExitError), "op's exit status stays in the chain")
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// fakeOp puts an executable "op" first in PATH that plays
// "op read --no-newline <ref>" from secrets, and returns a function listing the
// references it was asked to read. An unknown reference fails like op does,
// with padded stderr to exercise trimming, silentRef fails with no stderr, and
// slowRef blocks until killed. Failures also print fakeSecret on stdout, so
// tests catch an error that carries op's output. It calls t.Setenv, so the
// test cannot run in parallel, and the returned function is safe to call from
// any goroutine.
func fakeOp(t *testing.T, secrets map[string]string) func() []string {
	t.Helper()

	dir := t.TempDir()
	log := filepath.Join(dir, "refs")

	var script strings.Builder

	fmt.Fprintf(&script, `#!/bin/sh
if [ $# -ne 3 ] || [ "$1" != read ] || [ "$2" != --no-newline ]; then
	echo "unexpected op arguments: $*" >&2
	exit 2
fi
printf '%%s\n' "$3" >> %s
case "$3" in
%s) exec sleep 60 ;;
%s) printf '%%s' %s; exit 1 ;;
`, shellQuote(log), shellQuote(slowRef), shellQuote(silentRef), shellQuote(fakeSecret))

	for ref, secret := range secrets {
		fmt.Fprintf(&script, "%s) printf '%%s' %s ;;\n", shellQuote(ref), shellQuote(secret))
	}

	fmt.Fprintf(&script, "*) printf '%%s' %s; echo '  [ERROR] item not found  ' >&2; exit 1 ;;\nesac\n",
		shellQuote(fakeSecret))

	op := filepath.Join(dir, "op")
	require.NoError(t, os.WriteFile(op, []byte(script.String()), 0o700)) //nolint:gosec // the script must be executable
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return func() []string {
		data, err := os.ReadFile(log) //nolint:gosec // test temp file
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		// Errorf, not require: the cancel goroutine calls this too.
		if err != nil {
			t.Errorf("read the fake op log: %v", err)

			return nil
		}

		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
}

const (
	// slowRef makes the fake op block until it is killed.
	slowRef = "op://Test/Slow/credential"
	// emptyRef makes the fake op succeed with no output.
	emptyRef = "op://Test/Empty/credential"
	// silentRef makes the fake op fail without stderr.
	silentRef = "op://Test/Silent/credential"
)

// shellQuote quotes s as one single-quoted sh word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// cancelWhenStarted cancels once op has logged a reference, so the kill path
// runs instead of Start's context check. It returns early when ctx ends first,
// so a fake op that never starts does not leak the goroutine.
func cancelWhenStarted(ctx context.Context, cancel context.CancelFunc, refs func() []string) {
	for len(refs()) == 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Millisecond):
		}
	}

	cancel()
}

// assertResolveError checks a resolution error: it contains every want, never
// the resolved value or notWant, and wraps is when set.
func assertResolveError(t *testing.T, err error, want []string, is error, notWant string) {
	t.Helper()
	require.Error(t, err)
	assert.NotContains(t, err.Error(), fakeSecret, "errors never carry the resolved value")

	for _, w := range want {
		assert.Contains(t, err.Error(), w)
	}

	if is != nil {
		require.ErrorIs(t, err, is)
	}

	if notWant != "" {
		assert.NotContains(t, err.Error(), notWant)
	}
}

// TestOpReferenceOnlyForAPIClient runs the real wiring with op absent from
// PATH: commands without an API client never touch 1Password, and one that
// needs the client reports the missing op binary by variable name.
func TestOpReferenceOnlyForAPIClient(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("TSCLI_API_KEY", "op://x/y/z")
	t.Setenv("PATH", t.TempDir())

	tests := map[string]struct {
		args    []string
		wantErr bool
	}{
		"skill never runs op":      {args: []string{"skill"}},
		"devices list resolves it": {args: []string{"devices", "list"}, wantErr: true},
	}

	t.Run("--help never runs op", func(t *testing.T) {
		var stdout bytes.Buffer

		// Kong keeps parsing when Exit returns, so stop it the way os.Exit would.
		type exited struct{ code int }

		parser, err := kong.New(&CLI{}, append(options(t.Context()),
			kong.Writers(&stdout, &bytes.Buffer{}),
			kong.Exit(func(c int) { panic(exited{c}) }))...)
		require.NoError(t, err)

		code := -1

		func() {
			defer func() {
				if r, ok := recover().(exited); ok {
					code = r.code
				}
			}()

			_, err = parser.Parse([]string{"--help"})
		}()

		require.NoError(t, err)
		assert.Equal(t, 0, code)
		assert.Contains(t, stdout.String(), "1Password")
	})

	for name, tt := range tests { //nolint:paralleltest // t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			kctx, err := newParser(t, &CLI{}).Parse(tt.args)
			require.NoError(t, err)

			kctx.BindTo(&bytes.Buffer{}, (*io.Writer)(nil))

			err = kctx.Run()
			if !tt.wantErr {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, exec.ErrNotFound)
			assert.ErrorContains(t, err, "resolve TSCLI_API_KEY from op://x/y/z")
		})
	}
}
