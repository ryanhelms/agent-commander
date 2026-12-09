package isolatedcontainer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"agentcommander.network/hostkit/argumentdigest"
)

// PreStart is daemon-reported identity, not a principal, placement proof or
// authorization. A future trusted owner must durably bind it to a reservation.
type PreStart struct {
	Reservation string
	ContainerID string
	ImageID     string
}

// PreStartCheck must recheck current policy, placement and lease, and durably
// associate the full ID with the reserved attempt before returning nil. It is
// synchronous, must be bounded, and must honor cancellation; this package
// cannot interrupt a callback that does not cooperate. No production
// implementation exists.
type PreStartCheck func(context.Context, PreStart) error

// RunChecked is an unwired create/inspect/start experiment. It does not prove
// daemon identity, mount identity, process identity, isolation or crash
// recovery. It checks selected reported settings, not all daemon/runtime
// controls. Arguments, environment and image are trusted and contain no
// credentials. Unknown outcomes require external reconciliation, not retry.
func RunChecked(ctx context.Context, reservation string, c Config, check PreStartCheck) (Outcome, error) {
	if check == nil {
		return NotStarted, errors.New("pre-start recheck is required")
	}
	c.Command = append([]string(nil), c.Command...)
	return runMode(ctx, reservation, c, nil, check)
}

type boundedOutput struct {
	buffer bytes.Buffer
	limit  int
}

func (b *boundedOutput) Write(data []byte) (int, error) {
	if len(data) > b.limit-b.buffer.Len() {
		return 0, errors.New("Docker response exceeds limit")
	}
	return b.buffer.Write(data)
}

func (b *boundedOutput) Bytes() []byte  { return b.buffer.Bytes() }
func (b *boundedOutput) String() string { return b.buffer.String() }

func runChecked(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, reservation string, c Config, checkout string, imageEnv []string, check PreStartCheck) (Outcome, error) {
	unknown := func(err error) (Outcome, error) { return Unknown, errors.Join(err, ctx.Err(), context.Cause(ctx)) }
	create := command(ctx, append([]string{"create"}, profileArgs(reservation, c, checkout)...)...)
	output := &boundedOutput{limit: 256}
	create.Stdout = output
	if err := create.Start(); err != nil {
		return NotStarted, errors.Join(err, ctx.Err(), context.Cause(ctx))
	}
	if err := create.Wait(); err != nil {
		return unknown(err)
	}
	id := strings.TrimSpace(output.String())
	if !containerID.MatchString(id) {
		return unknown(errors.New("created container identity is unavailable"))
	}
	inspectCreated := func(ctx context.Context) error {
		return validateCreated(ctx, command, id, reservation, c, checkout, imageEnv)
	}
	if err := inspectCreated(ctx); err != nil {
		return unknown(err)
	}
	if err := check(ctx, PreStart{Reservation: reservation, ContainerID: id, ImageID: c.ImageID}); err != nil {
		return removeNeverStarted(ctx, command, id, inspectCreated, err)
	}
	if err := ctx.Err(); err != nil {
		return removeNeverStarted(ctx, command, id, inspectCreated, errors.Join(err, context.Cause(ctx)))
	}
	if err := inspectCreated(ctx); err != nil {
		return unknown(err)
	}
	start := command(ctx, "start", "-a", "-i", id)
	start.Stdin, start.Stdout, start.Stderr = c.Stdin, c.Stdout, c.Stderr
	if err := start.Start(); err != nil {
		return removeNeverStarted(ctx, command, id, inspectCreated, errors.Join(err, ctx.Err(), context.Cause(ctx)))
	}
	waitErr := start.Wait()
	runErr := errors.Join(waitErr, ctx.Err(), context.Cause(ctx))
	exit, normalExit := waitErr.(*exec.ExitError)
	// CLI failure or signal may leave a daemon request in flight.
	abnormal := waitErr != nil && (!normalExit || exit.ExitCode() < 0 || exit.ExitCode() == 125)
	return finishContainer(ctx, command, id, reservation, id, runErr, abnormal)
}

func removeNeverStarted(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, id string, inspect func(context.Context) error, reason error) (Outcome, error) {
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := inspect(cleanup); err != nil {
		return Unknown, errors.Join(reason, err, ctx.Err(), context.Cause(ctx))
	}
	if err := command(cleanup, "rm", id).Run(); err != nil {
		return Unknown, errors.Join(reason, err, ctx.Err(), context.Cause(ctx))
	}
	return NotStarted, errors.Join(reason, ctx.Err(), context.Cause(ctx))
}

type createdContainer struct {
	ID, Image string
	State     *struct {
		Status  string
		Running *bool
	}
	Config *struct {
		User, WorkingDir            string
		AttachStdin, OpenStdin, Tty *bool
		Entrypoint, Cmd, Env        []string
		Labels                      map[string]string
		Volumes, ExposedPorts       map[string]json.RawMessage
		Healthcheck                 *struct{ Test []string }
	}
	HostConfig *struct {
		NetworkMode, PidMode, IpcMode, UTSMode, UsernsMode, CgroupnsMode, Runtime       string
		Privileged, ReadonlyRootfs, AutoRemove, PublishAllPorts, OomKillDisable         *bool
		CapAdd, CapDrop, SecurityOpt                                                    []string
		PidsLimit, Memory, NanoCpus                                                     *int64
		Devices, DeviceRequests, DeviceCgroupRules, VolumesFrom, Binds, GroupAdd, Links []json.RawMessage
		StorageOpt, Sysctls                                                             map[string]json.RawMessage
		RestartPolicy                                                                   *struct {
			Name              string
			MaximumRetryCount *int
		}
		PortBindings map[string]json.RawMessage
		Tmpfs        map[string]string
		Mounts       []struct {
			Type, Source, Target                     string
			ReadOnly                                 bool
			BindOptions, VolumeOptions, TmpfsOptions json.RawMessage
		}
	}
	Mounts []struct {
		Type, Source, Destination, Propagation string
		RW                                     *bool
	}
}

func validateCreated(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, id, reservation string, c Config, checkout string, imageEnv []string) error {
	cmd := command(ctx, "inspect", id)
	out := &boundedOutput{limit: 1 << 20}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return errors.Join(errors.New("created container inspection unavailable"), err)
	}
	var raw []json.RawMessage
	if json.Unmarshal(out.Bytes(), &raw) != nil || len(raw) != 1 {
		return errors.New("created container inspection invalid")
	}
	if _, err := argumentdigest.CanonicalV1(raw[0]); err != nil || !requiredInspectionFields(raw[0]) {
		return errors.New("created container inspection ambiguous or incomplete")
	}
	var records []createdContainer
	if json.Unmarshal(out.Bytes(), &records) != nil || len(records) != 1 {
		return errors.New("created container inspection invalid")
	}
	x := records[0]
	if x.ID != id || x.Image != c.ImageID || x.State == nil || x.State.Status != "created" || x.State.Running == nil || *x.State.Running || x.Config == nil || x.HostConfig == nil {
		return errors.New("created container identity or state mismatch")
	}
	config, host := x.Config, x.HostConfig
	if host.Runtime != "runc" || host.OomKillDisable == nil || *host.OomKillDisable || len(host.Sysctls) != 0 {
		return errors.New("created container runtime, OOM or sysctl profile mismatch")
	}
	if host.PublishAllPorts == nil || *host.PublishAllPorts || host.RestartPolicy == nil || host.RestartPolicy.Name != "no" || host.RestartPolicy.MaximumRetryCount == nil || *host.RestartPolicy.MaximumRetryCount != 0 || len(host.Links) != 0 {
		return errors.New("created container restart or port profile mismatch")
	}
	if len(host.Mounts) == 1 && (!emptyJSON(host.Mounts[0].BindOptions) || !emptyJSON(host.Mounts[0].VolumeOptions) || !emptyJSON(host.Mounts[0].TmpfsOptions)) {
		return errors.New("created container mount options are unsupported")
	}
	if config.User != "65534:65534" || config.WorkingDir != "/workspace" || config.AttachStdin == nil || !*config.AttachStdin || config.OpenStdin == nil || !*config.OpenStdin || config.Tty == nil || *config.Tty || !slices.Equal(config.Entrypoint, []string{c.Entrypoint}) || !slices.Equal(config.Cmd, c.Command) || !slices.Equal(config.Env, imageEnv) || len(config.Volumes)+len(config.ExposedPorts) != 0 || len(config.Labels) != 1 || config.Labels["agentcommander.instance"] != reservation || config.Healthcheck == nil || !slices.Equal(config.Healthcheck.Test, []string{"NONE"}) {
		return errors.New("created container configuration mismatch")
	}
	if host.NetworkMode != "none" || host.Privileged == nil || *host.Privileged || host.ReadonlyRootfs == nil || !*host.ReadonlyRootfs || host.AutoRemove == nil || *host.AutoRemove || len(host.CapAdd) != 0 || !slices.Equal(host.CapDrop, []string{"ALL"}) || !slices.Equal(host.SecurityOpt, []string{"no-new-privileges"}) || host.PidsLimit == nil || *host.PidsLimit != 64 || host.Memory == nil || *host.Memory != 256<<20 || host.NanoCpus == nil || *host.NanoCpus != 1_000_000_000 || len(host.Devices)+len(host.DeviceRequests)+len(host.DeviceCgroupRules)+len(host.VolumesFrom)+len(host.Binds)+len(host.GroupAdd)+len(host.StorageOpt)+len(host.PortBindings) != 0 || host.PidMode != "" || host.IpcMode != "private" || host.UTSMode != "" || host.UsernsMode != "" || host.CgroupnsMode != "private" {
		return errors.New("created container isolation profile mismatch")
	}
	if len(host.Tmpfs) != 1 || host.Tmpfs["/tmp"] != "rw,nosuid,nodev,noexec,size=32m,mode=1777" || len(host.Mounts) != 1 || host.Mounts[0].Type != "bind" || host.Mounts[0].Source != checkout || host.Mounts[0].Target != "/workspace" || host.Mounts[0].ReadOnly || len(x.Mounts) != 1 || x.Mounts[0].Type != "bind" || x.Mounts[0].Source != checkout || x.Mounts[0].Destination != "/workspace" || x.Mounts[0].RW == nil || !*x.Mounts[0].RW || x.Mounts[0].Propagation != "rprivate" {
		return errors.New("created container mount profile mismatch")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("created container inspection canceled: %w", err)
	}
	return nil
}

func requiredInspectionFields(raw []byte) bool {
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil || !hasFields(root, "Id", "Image", "State", "Config", "HostConfig", "Mounts") {
		return false
	}
	var state, config, host map[string]json.RawMessage
	if json.Unmarshal(root["State"], &state) != nil || !hasFields(state, "Status", "Running") || json.Unmarshal(root["Config"], &config) != nil || !hasFields(config, "User", "WorkingDir", "AttachStdin", "OpenStdin", "Tty", "Entrypoint", "Cmd", "Env", "Volumes", "Labels", "Healthcheck") || json.Unmarshal(root["HostConfig"], &host) != nil {
		return false
	}
	return hasFields(host, "NetworkMode", "PidMode", "IpcMode", "UTSMode", "UsernsMode", "CgroupnsMode", "Runtime", "OomKillDisable", "Privileged", "ReadonlyRootfs", "AutoRemove", "PublishAllPorts", "RestartPolicy", "CapAdd", "CapDrop", "SecurityOpt", "PidsLimit", "Memory", "NanoCpus", "Devices", "DeviceRequests", "DeviceCgroupRules", "VolumesFrom", "Binds", "GroupAdd", "Links", "PortBindings", "Tmpfs", "Mounts")
}

func validImageInspection(data []byte) bool {
	var raw []json.RawMessage
	if json.Unmarshal(data, &raw) != nil || len(raw) != 1 {
		return false
	}
	if _, err := argumentdigest.CanonicalV1(raw[0]); err != nil {
		return false
	}
	var root, config map[string]json.RawMessage
	return json.Unmarshal(raw[0], &root) == nil && hasFields(root, "Id", "Os", "Architecture", "Config") && json.Unmarshal(root["Config"], &config) == nil && hasFields(config, "Env")
}

func validCompletionInspection(data []byte) bool {
	var raw []json.RawMessage
	if json.Unmarshal(data, &raw) != nil || len(raw) != 1 {
		return false
	}
	if _, err := argumentdigest.CanonicalV1(raw[0]); err != nil {
		return false
	}
	var root, stateFields, configFields map[string]json.RawMessage
	if json.Unmarshal(raw[0], &root) != nil || !hasFields(root, "Id", "State", "Config") || json.Unmarshal(root["State"], &stateFields) != nil || !hasFields(stateFields, "Status", "Running", "ExitCode") || json.Unmarshal(root["Config"], &configFields) != nil || !hasFields(configFields, "Labels") {
		return false
	}
	var state struct {
		Status   string
		Running  *bool
		ExitCode *int
	}
	if json.Unmarshal(root["State"], &state) != nil || state.Running == nil || state.ExitCode == nil || *state.ExitCode < 0 || *state.ExitCode > 255 {
		return false
	}
	return state.Status == "running" && *state.Running || (state.Status == "created" || state.Status == "exited") && !*state.Running
}

func emptyJSON(raw json.RawMessage) bool { return len(raw) == 0 || bytes.Equal(raw, []byte("null")) }

func hasFields(fields map[string]json.RawMessage, names ...string) bool {
	for _, name := range names {
		if _, ok := fields[name]; !ok {
			return false
		}
	}
	return true
}
