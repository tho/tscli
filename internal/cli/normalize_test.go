package cli //nolint:testpackage // testing unexported normalize/parse functions

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"
)

func Test_parsePostureAttributeValue(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input   string
		typ     string
		want    any
		wantErr string
	}{
		"integer":             {input: "42", typ: "auto", want: int64(42)},
		"negative integer":    {input: "-7", typ: "auto", want: int64(-7)},
		"zero":                {input: "0", typ: "auto", want: int64(0)},
		"one as int not bool": {input: "1", typ: "auto", want: int64(1)},
		"bool true":           {input: "true", typ: "auto", want: true},
		"bool false":          {input: "false", typ: "auto", want: false},
		"short bool t":        {input: "t", typ: "auto", want: true},
		"string":              {input: "hello", typ: "auto", want: "hello"},
		"empty string":        {input: "", typ: "auto", want: ""},
		"float as string":     {input: "3.14", typ: "auto", want: "3.14"},
		"large integer":       {input: "9007199254740991", typ: "auto", want: int64(9007199254740991)},
		"leading zeros":       {input: "007", typ: "auto", want: int64(7)},

		"forced string digits":  {input: "007", typ: "string", want: "007"},
		"forced string bool":    {input: "true", typ: "string", want: "true"},
		"forced number int":     {input: "42", typ: "number", want: int64(42)},
		"forced number float":   {input: "1.5", typ: "number", wantErr: "invalid number"},
		"forced number invalid": {input: "abc", typ: "number", wantErr: "invalid number"},
		"forced bool":           {input: "false", typ: "bool", want: false},
		"forced bool invalid":   {input: "yes", typ: "bool", wantErr: "invalid boolean"},

		// The API only accepts JSON-safe integers (up to 2^53-1 in magnitude),
		// and never floats or exponent notation.
		"forced number at the safe limit":    {input: "9007199254740991", typ: "number", want: int64(9007199254740991)},
		"forced number above the safe limit": {input: "9007199254740992", typ: "number", wantErr: "invalid number"},
		"forced number NaN":                  {input: "NaN", typ: "number", wantErr: "invalid number"},
		"forced number exponent":             {input: "1e3", typ: "number", wantErr: "invalid number"},
		"auto above the safe limit is text":  {input: "9007199254740992", typ: "auto", want: "9007199254740992"},
		"auto exponent is text":              {input: "1e3", typ: "auto", want: "1e3"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := parsePostureAttributeValue(tt.input, tt.typ)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func Test_normalizeScopes(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input []string
		want  []string
	}{
		"single scope":       {input: []string{"read"}, want: []string{"read"}},
		"comma-separated":    {input: []string{"read,write"}, want: []string{"read", "write"}},
		"spaces":             {input: []string{"read, write"}, want: []string{"read", "write"}},
		"multiple args":      {input: []string{"read", "write"}, want: []string{"read", "write"}},
		"mixed":              {input: []string{"read,write", "admin"}, want: []string{"read", "write", "admin"}},
		"empty filtered out": {input: []string{""}, want: []string{}},
		"nil input":          {input: nil, want: []string{}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := normalizeScopes(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func Test_normalizeStringList(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input []string
		want  []string
	}{
		"single item":         {input: []string{"a"}, want: []string{"a"}},
		"comma-separated":     {input: []string{"a,b,c"}, want: []string{"a", "b", "c"}},
		"space-separated":     {input: []string{"a b c"}, want: []string{"a", "b", "c"}},
		"comma and space":     {input: []string{"a, b, c"}, want: []string{"a", "b", "c"}},
		"multiple args":       {input: []string{"a", "b"}, want: []string{"a", "b"}},
		"empty strings":       {input: []string{""}, want: []string{}},
		"extra whitespace":    {input: []string{"  a , b  "}, want: []string{"a", "b"}},
		"nil input":           {input: nil, want: []string{}},
		"mixed commas spaces": {input: []string{"a,b", "c d"}, want: []string{"a", "b", "c", "d"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := normalizeStringList(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func Test_normalizePrefix(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		items  []string
		prefix string
		want   []string
	}{
		"adds prefix":      {items: []string{"server"}, prefix: "tag:", want: []string{"tag:server"}},
		"idempotent":       {items: []string{"tag:server"}, prefix: "tag:", want: []string{"tag:server"}},
		"mixed":            {items: []string{"tag:a", "b"}, prefix: "tag:", want: []string{"tag:a", "tag:b"}},
		"trims whitespace": {items: []string{" server "}, prefix: "tag:", want: []string{"tag:server"}},
		"empty input":      {items: []string{}, prefix: "tag:", want: []string{}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := normalizePrefix(tt.items, tt.prefix)
			assert.Equal(t, tt.want, got)
		})
	}
}

func Test_normalizeTags(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input []string
		want  []string
	}{
		"adds prefix":      {input: []string{"server"}, want: []string{"tag:server"}},
		"already prefixed": {input: []string{"tag:server"}, want: []string{"tag:server"}},
		"comma-separated":  {input: []string{"server,web"}, want: []string{"tag:server", "tag:web"}},
		"mixed prefix":     {input: []string{"tag:a,b"}, want: []string{"tag:a", "tag:b"}},
		"space-separated":  {input: []string{"server web"}, want: []string{"tag:server", "tag:web"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := normalizeTags(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func Test_normalizeSubscriptions(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input       []string
		want        []tailscale.WebhookSubscriptionType
		wantErr     string
		wantWarning string // the unknown name expected in the single WARN line
	}{
		"single": {
			input: []string{"nodeCreated"},
			want:  []tailscale.WebhookSubscriptionType{"nodeCreated"},
		},
		"comma-separated": {
			input: []string{"nodeCreated,nodeDeleted"},
			want:  []tailscale.WebhookSubscriptionType{"nodeCreated", "nodeDeleted"},
		},
		"multiple args": {
			input: []string{"nodeCreated", "nodeDeleted"},
			want:  []tailscale.WebhookSubscriptionType{"nodeCreated", "nodeDeleted"},
		},
		"mixed commas and args": {
			input: []string{"nodeCreated,nodeDeleted", "subnetIPForwardingNotEnabled"},
			want:  []tailscale.WebhookSubscriptionType{"nodeCreated", "nodeDeleted", "subnetIPForwardingNotEnabled"},
		},
		"empty rejected": {
			input:   []string{""},
			wantErr: "no subscriptions specified",
		},
		"unknown is forwarded with a warning": {
			input:       []string{"nodeCreated,nodeExploded"},
			want:        []tailscale.WebhookSubscriptionType{"nodeCreated", "nodeExploded"},
			wantWarning: "nodeExploded",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var logBuf bytes.Buffer

			logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

			got, err := normalizeSubscriptions(t.Context(), logger, tt.input)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)

			if tt.wantWarning == "" {
				assert.Empty(t, logBuf.String(), "known subscriptions must not log")

				return
			}

			lines := logLines(&logBuf)
			require.Len(t, lines, 1, "exactly one warning, got: %q", logBuf.String())
			assert.Contains(t, lines[0], `"level":"WARN"`)
			assert.Contains(t, lines[0], `"subscription":"`+tt.wantWarning+`"`)
			assert.Contains(t, lines[0], `"known":"`)
		})
	}
}
