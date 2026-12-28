package dock

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("docker %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func ok(ctx context.Context, args ...string) bool {
	return exec.CommandContext(ctx, "docker", args...).Run() == nil
}

func NetworkExists(ctx context.Context, name string) bool {
	return ok(ctx, "network", "inspect", name)
}

func NetworkCreate(ctx context.Context, name string) error {
	_, err := run(ctx, "network", "create", name)
	return err
}

func NetworkRemove(ctx context.Context, name string) error {
	_, err := run(ctx, "network", "rm", name)
	return err
}

func ContainerExists(ctx context.Context, name string) bool {
	return ok(ctx, "container", "inspect", name)
}

func ContainerRemove(ctx context.Context, name string) error {
	_, err := run(ctx, "rm", "-f", name)
	return err
}

type RunOpts struct {
	Image   string
	Name    string
	Network string
	Ports   map[string]string
	Env     map[string]string
	Volumes map[string]string
	// Arguments for the image's entrypoint. Empty keeps the image's own.
	Cmd []string
	TTY bool
}

func Run(ctx context.Context, o RunOpts) (string, error) {
	args := []string{"run", "-d", "--name", o.Name}
	if o.TTY {
		args = append(args, "-t")
	}
	if o.Network != "" {
		args = append(args, "--network", o.Network)
	}
	for host, cont := range o.Ports {
		args = append(args, "-p", host+":"+cont)
	}
	for k, v := range o.Env {
		args = append(args, "-e", k+"="+v)
	}
	for host, cont := range o.Volumes {
		args = append(args, "-v", host+":"+cont)
	}
	args = append(args, o.Image)
	args = append(args, o.Cmd...)
	return run(ctx, args...)
}

// RunOnce runs a container to completion and hands back what it printed.
//
// Run() is for services: detached, long-lived, polled for readiness. A test run
// is the other shape -- start it, let it finish, judge it by its exit code -- so
// this is `docker run --rm` with a command, and it blocks.
//
// Output is stdout and stderr combined, because a failing test run puts the part
// you need to read across both.
func RunOnce(ctx context.Context, o RunOnceOpts) (string, error) {
	args := []string{"run", "--rm"}
	if o.Name != "" {
		args = append(args, "--name", o.Name)
	}
	if o.Network != "" {
		args = append(args, "--network", o.Network)
	}
	for k, v := range o.Env {
		args = append(args, "-e", k+"="+v)
	}
	for host, cont := range o.Volumes {
		args = append(args, "-v", host+":"+cont)
	}
	if o.WorkDir != "" {
		args = append(args, "-w", o.WorkDir)
	}
	if o.Entrypoint != "" {
		args = append(args, "--entrypoint", o.Entrypoint)
	}
	args = append(args, o.Image)
	args = append(args, o.Cmd...)

	cmd := exec.CommandContext(ctx, "docker", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	// The output is returned either way: on failure it IS the diagnosis.
	return strings.TrimSpace(out.String()), err
}

type RunOnceOpts struct {
	Image      string
	Name       string
	Network    string
	Env        map[string]string
	Volumes    map[string]string
	WorkDir    string
	Entrypoint string
	Cmd        []string
}

// ExecStdin runs a command in a container with something on its standard input.
//
// Separate from Exec because `docker exec` needs -i to keep stdin attached, and
// attaching it unconditionally would change how every other call behaves.
// Used for secrets: a password passed this way never appears in a process list
// or a command log the way an argument would.
func ExecStdin(ctx context.Context, container, stdin string, args ...string) (string, error) {
	full := append([]string{"exec", "-i", container}, args...)

	cmd := exec.CommandContext(ctx, "docker", full...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("docker exec %s: %s", container, msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func Exec(ctx context.Context, container string, env map[string]string, args ...string) (string, error) {
	full := []string{"exec"}
	for k, v := range env {
		full = append(full, "-e", k+"="+v)
	}
	full = append(full, container)
	full = append(full, args...)

	cmd := exec.CommandContext(ctx, "docker", full...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("docker exec %s: %s", container, msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func Cleanup(ctx context.Context, prefix string) error {
	var errs []string

	ids, err := run(ctx, "ps", "-aq", "--filter", "name="+prefix)
	if err != nil {
		errs = append(errs, err.Error())
	}
	for _, id := range strings.Fields(ids) {
		if _, err := run(ctx, "rm", "-f", id); err != nil {
			errs = append(errs, err.Error())
		}
	}

	nets, err := run(ctx, "network", "ls", "-q", "--filter", "name="+prefix)
	if err != nil {
		errs = append(errs, err.Error())
	}
	for _, id := range strings.Fields(nets) {
		if _, err := run(ctx, "network", "rm", id); err != nil {
			errs = append(errs, err.Error())
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func Logs(ctx context.Context, container string) (stdout, stderr string, err error) {
	cmd := exec.CommandContext(ctx, "docker", "logs", container)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("docker logs %s: %w", container, err)
	}
	return out.String(), errb.String(), nil
}

func Signal(ctx context.Context, container, signal string) error {
	_, err := run(ctx, "kill", "--signal", signal, container)
	return err
}

// Restart stops the container with SIGTERM and starts it again, with the same
// environment and mounts. It returns when the new process has been started,
// not when it is ready.
func Restart(ctx context.Context, container string) error {
	_, err := run(ctx, "restart", "--time", "30", container)
	return err
}

func State(ctx context.Context, container string) (running bool, exitCode int, err error) {
	out, err := run(ctx, "inspect", "-f", "{{.State.Running}} {{.State.ExitCode}}", container)
	if err != nil {
		return false, 0, err
	}
	var r string
	if _, err := fmt.Sscan(out, &r, &exitCode); err != nil {
		return false, 0, fmt.Errorf("docker inspect %s: %q: %w", container, out, err)
	}
	return r == "true", exitCode, nil
}
