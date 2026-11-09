package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/alecthomas/kong"
	"tailscale.com/client/tailscale/v2"
)

// LoggingCmd manages logging configuration for the tailnet.
type LoggingCmd struct {
	GetLogstream        GetLogstreamConfigurationCmd    `cmd:"" help:"Get logstream configuration." name:"get-logstream"`
	SetLogstream        SetLogstreamConfigurationCmd    `cmd:"" help:"Set logstream configuration." name:"set-logstream"`
	DeleteLogstream     DeleteLogstreamConfigurationCmd `cmd:"" help:"Delete logstream configuration." name:"delete-logstream"`
	CreateAWSExternalID CreateAWSExternalIDCmd          `cmd:"" help:"Create or get AWS external ID." name:"create-aws-external-id"`
	ValidateAWSTrust    ValidateAWSTrustPolicyCmd       `cmd:"" help:"Validate AWS trust policy." name:"validate-aws-trust"`
	GetNetworkFlowLogs  GetNetworkFlowLogsCmd           `cmd:"" help:"Get network flow logs." name:"get-network-flow-logs"`
}

// Help provides extended help for contextual --help output.
func (*LoggingCmd) Help() string {
	return "Log streaming (get-logstream, set-logstream, delete-logstream) is configured per log type: " +
		"\"configuration\" for configuration audit logs and \"network\" for network flow logs. " +
		"The AWS subcommands prepare cross-account streaming to S3.\n\n" +
		"get-network-flow-logs returns raw flow records. The output is always large, so redirect it " +
		"to a file before processing. Run \"tscli skill show\" for the record format and how to interpret " +
		"the traffic arrays."
}

// GetLogstreamConfigurationCmd retrieves the logstream configuration.
type GetLogstreamConfigurationCmd struct {
	LogType string `arg:"" enum:"configuration,network" help:"Log type (configuration or network)."`
}

// Help provides extended help for contextual --help output.
func (*GetLogstreamConfigurationCmd) Help() string {
	return "Returns the log streaming configuration for the specified log type. " +
		"Use configuration for config audit logs and network for network flow logs. " +
		"Returns a 404 error when streaming is not configured."
}

// Run executes the get logstream configuration command.
func (cmd *GetLogstreamConfigurationCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	logType := tailscale.LogType(cmd.LogType)

	config, err := client.Logging().LogstreamConfiguration(ctx, logType)
	if err != nil {
		return fmt.Errorf("get logstream configuration: %w", err)
	}

	return OutputJSON(w, config)
}

// SetLogstreamConfigurationCmd sets the logstream configuration.
type SetLogstreamConfigurationCmd struct {
	Confirm

	File    string `help:"Read configuration from file (or stdin if omitted or -)." short:"f"`
	LogType string `arg:"" enum:"configuration,network" help:"Log type (configuration or network)."`
}

// Help provides extended help for contextual --help output.
func (*SetLogstreamConfigurationCmd) Help() string {
	return "Replaces the whole log streaming configuration for a log type. " +
		"Pass JSON with --file or on stdin. The shape depends on destinationType (splunk, elastic, " +
		"panther, cribl, crowdstrike, datadog, axiom, s3, or gcs), for example url and token fields. " +
		"compressionFormat is zstd, gzip, or none (default none), and uploadPeriodMinutes is at most 1440.\n\n" +
		"The configuration holds secrets, so unlike the DNS setters there is no inline --config flag: " +
		"it would leave them in shell history.\n\n" +
		"Unknown keys are rejected, but the logType key that get-logstream prints is accepted and ignored. " +
		"Secrets (token, s3SecretAccessKey) are never returned by get-logstream, so add them back before " +
		"passing its output to set-logstream."
}

// Run executes the set logstream configuration command.
func (cmd *SetLogstreamConfigurationCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	logType := tailscale.LogType(cmd.LogType)

	data, err := readFileOrStdin(cmd.File)
	if err != nil {
		return fmt.Errorf("read logstream configuration: %w", err)
	}

	// get-logstream output carries logType, which the set request does not
	// model; accept and ignore it so a get, edit, set round trip works, and
	// stay strict about every other key.
	var in struct {
		tailscale.SetLogstreamConfigurationRequest

		LogType string `json:"logType"`
	}
	if err := decodeStrict(data, &in); err != nil {
		return fmt.Errorf("parse logstream configuration: %w", err)
	}

	request := in.SetLogstreamConfigurationRequest

	if err := cmd.confirm(ctx, fmt.Sprintf("Set logstream configuration for %s?", cmd.LogType)); err != nil {
		return err
	}

	if err := client.Logging().SetLogstreamConfiguration(ctx, logType, request); err != nil {
		return fmt.Errorf("set logstream configuration: %w", err)
	}

	logger.InfoContext(ctx, "logstream configuration updated",
		slog.String("log_type", cmd.LogType),
	)

	return nil
}

// DeleteLogstreamConfigurationCmd deletes the logstream configuration.
type DeleteLogstreamConfigurationCmd struct {
	Confirm

	LogType string `arg:"" enum:"configuration,network" help:"Log type (configuration or network)."`
}

// Help provides extended help for contextual --help output.
func (*DeleteLogstreamConfigurationCmd) Help() string {
	return "Removes the log streaming configuration for the specified log type, " +
		"stopping log delivery to the external destination."
}

// Run executes the delete logstream configuration command.
func (cmd *DeleteLogstreamConfigurationCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	logType := tailscale.LogType(cmd.LogType)

	if err := cmd.confirm(ctx, fmt.Sprintf("Delete logstream configuration for %s?", cmd.LogType)); err != nil {
		return err
	}

	if err := client.Logging().DeleteLogstreamConfiguration(ctx, logType); err != nil {
		return fmt.Errorf("delete logstream configuration: %w", err)
	}

	logger.InfoContext(ctx, "logstream configuration deleted",
		slog.String("log_type", cmd.LogType),
	)

	return nil
}

// CreateAWSExternalIDCmd creates or gets an AWS external ID.
type CreateAWSExternalIDCmd struct {
	Confirm

	Reusable bool `help:"Return the same unlinked ID on later --reusable calls."`
}

// Help provides extended help for contextual --help output.
func (*CreateAWSExternalIDCmd) Help() string {
	return "Creates a new AWS external ID for cross-account log streaming, or returns an existing one. " +
		"With --reusable, later calls that also pass --reusable return the same ID until it is linked " +
		"to an AWS account. Without it, a new ID is created each time."
}

// Run executes the create AWS external ID command.
func (cmd *CreateAWSExternalIDCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if err := cmd.confirm(ctx, "Create AWS external ID?"); err != nil {
		return err
	}

	externalID, err := client.Logging().CreateOrGetAwsExternalId(ctx, cmd.Reusable)
	if err != nil {
		return fmt.Errorf("create or get AWS external ID: %w", err)
	}

	logger.InfoContext(ctx, "AWS external ID created",
		slog.String("external_id", externalID.ExternalID),
	)

	return OutputJSON(w, externalID)
}

// ValidateAWSTrustPolicyCmd validates an AWS trust policy.
type ValidateAWSTrustPolicyCmd struct {
	ExternalID string `help:"AWS external ID returned by create-aws-external-id." required:"true"`
	RoleARN    string `help:"ARN of the IAM role with the trust policy to validate." required:"true"`
}

// Help provides extended help for contextual --help output.
func (*ValidateAWSTrustPolicyCmd) Help() string {
	return "Checks that Tailscale can assume the IAM role with, and only with, the given external ID, " +
		"and fails with HTTP 422 if not. " +
		"Use this to verify the trust policy before configuring S3 log streaming."
}

// Run executes the validate AWS trust policy command.
func (cmd *ValidateAWSTrustPolicyCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := client.Logging().ValidateAWSTrustPolicy(ctx, cmd.ExternalID, cmd.RoleARN); err != nil {
		return fmt.Errorf("validate AWS trust policy: %w", err)
	}

	logger.InfoContext(ctx, "AWS trust policy is valid")

	return nil
}

// GetNetworkFlowLogsCmd retrieves network flow logs.
type GetNetworkFlowLogsCmd struct {
	Since TimeSpec `required:"true" placeholder:"TIME|DURATION" help:"Start of the range: an RFC3339 time, or a duration ago such as 24h."`
	Until TimeSpec `placeholder:"TIME|DURATION" help:"End of the range: an RFC3339 time, or a duration ago such as 1h (default: now)."`
}

// Help provides extended help for contextual --help output.
func (*GetNetworkFlowLogsCmd) Help() string {
	return "Retrieves network flow logs for a time range. " +
		"--since is required and --until defaults to now. Each takes an RFC3339 time or a duration " +
		"before now (for example 1h or 24h). Logs cover the last 30 days, require a Premium " +
		"or Enterprise plan, and only include nodes running Tailscale v1.34 or later.\n\n" +
		"--since must be before --until. Both select records by the time the log service received them " +
		"(logged), which trails the traffic itself, so the newest minutes are incomplete. " +
		"The response is a JSON array with one element per node per collection window of up to five seconds, each " +
		"holding virtualTraffic, subnetTraffic, exitTraffic, and physicalTraffic arrays whose src/dst " +
		"semantics differ. Output is always large: redirect it to a file. Records are streamed as they " +
		"arrive, so a failure mid-way leaves a truncated array on stdout and a non-zero exit. " +
		"Run \"tscli skill show\" for the full format and deduplication rules.\n\n" +
		"--timeout covers reading the whole response, so a timeout sized for other commands can cut " +
		"a long range short. Leave --timeout and TSCLI_TIMEOUT unset, or raise them, for this command."
}

// Run executes the get network flow logs command.
func (cmd *GetNetworkFlowLogsCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	start, end, err := cmd.window(time.Now())
	if err != nil {
		return err
	}

	flowParams := tailscale.NetworkFlowLogsRequest{
		Start: start,
		End:   end,
	}

	// Stream records as they arrive instead of buffering the whole response:
	// the output is always large and would otherwise be held in memory twice.
	stream := newJSONArrayWriter(w)

	handler := func(log tailscale.NetworkFlowLog) error {
		return stream.write(log)
	}

	if err := client.Logging().GetNetworkFlowLogs(ctx, flowParams, handler); err != nil {
		// Flush what arrived without closing the array: stdout then holds an
		// unterminated array that no JSON parser accepts, matching the help.
		if ferr := stream.flush(); ferr != nil {
			return errors.Join(fmt.Errorf("get network flow logs: %w", err), ferr)
		}

		return fmt.Errorf("get network flow logs: %w", err)
	}

	return stream.close()
}

// window resolves --since and --until against now into the API's start and end.
func (cmd *GetNetworkFlowLogsCmd) window(now time.Time) (start, end time.Time, err error) {
	if cmd.Since.Ago < 0 || cmd.Until.Ago < 0 {
		return time.Time{}, time.Time{}, errors.New("--since and --until durations must not be negative")
	}

	start = cmd.Since.resolve(now)
	end = cmd.Until.resolve(now)

	if !start.Before(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("--since (%s) must be before --until (%s)",
			start.Format(time.RFC3339), end.Format(time.RFC3339))
	}

	return start, end, nil
}

// jsonArrayWriter streams values as one indented JSON array, matching the
// layout OutputJSON produces for a slice, without holding every element.
type jsonArrayWriter struct {
	bw    *bufio.Writer
	count int
}

func newJSONArrayWriter(w io.Writer) *jsonArrayWriter {
	return &jsonArrayWriter{bw: bufio.NewWriter(w)}
}

func (j *jsonArrayWriter) write(v any) error {
	sep := ",\n  "
	if j.count == 0 {
		sep = "[\n  "
	}

	j.count++

	record, err := json.MarshalIndent(v, "  ", "  ")
	if err != nil {
		return fmt.Errorf("JSON encode: %w", err)
	}

	if _, err := j.bw.WriteString(sep); err != nil {
		return fmt.Errorf("write JSON array: %w", err)
	}

	if _, err := j.bw.Write(record); err != nil {
		return fmt.Errorf("write JSON array: %w", err)
	}

	return nil
}

// flush writes buffered records without terminating the array.
func (j *jsonArrayWriter) flush() error {
	if err := j.bw.Flush(); err != nil {
		return fmt.Errorf("write JSON array: %w", err)
	}

	return nil
}

func (j *jsonArrayWriter) close() error {
	tail := "\n]\n"
	if j.count == 0 {
		tail = "[]\n"
	}

	if _, err := j.bw.WriteString(tail); err != nil {
		return fmt.Errorf("write JSON array: %w", err)
	}

	if err := j.bw.Flush(); err != nil {
		return fmt.Errorf("write JSON array: %w", err)
	}

	return nil
}

// TimeSpec is a point in time given either as an absolute RFC3339 time (At) or
// as a duration before now (Ago). The zero value means now.
type TimeSpec struct {
	At  time.Time
	Ago time.Duration
}

// Decode parses an RFC3339 time or a Go duration such as 24h.
func (ts *TimeSpec) Decode(ctx *kong.DecodeContext) error {
	var s string
	if err := ctx.Scan.PopValueInto("time", &s); err != nil {
		return fmt.Errorf("read time value: %w", err)
	}

	if t, err := time.Parse(time.RFC3339, s); err == nil {
		*ts = TimeSpec{At: t}

		return nil
	}

	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("%q is neither an RFC3339 time nor a duration such as 24h", s)
	}

	*ts = TimeSpec{Ago: d}

	return nil
}

func (ts *TimeSpec) resolve(now time.Time) time.Time {
	if !ts.At.IsZero() {
		return ts.At
	}

	return now.Add(-ts.Ago)
}
