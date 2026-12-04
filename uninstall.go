package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type uninstallOptions struct {
	purge          bool
	keepConfig     bool
	keepSTT        bool
	nonInteractive bool

	homeDir        string
	installDir     string
	linkDir        string
	configDir      string
	srcDir         string
	executablePath string
	dockerEnvPath  string
	isTerminal     bool
	stdin          io.Reader
	stdout         io.Writer
	runCmd         func(ctx context.Context, name string, args ...string) error
	lookPath       func(file string) (string, error)
}

func runUninstall(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	purge := fs.Bool("purge", false, "Remove config directory and auto-cloned source without prompting")
	keepConfig := fs.Bool("keep-config", false, "Keep ~/.config/remote-cli-harness without prompting")
	keepSTT := fs.Bool("keep-stt", false, "Keep typhoon-asr binary and models")
	nonInteractive := fs.Bool("non-interactive", false, "Do not prompt for confirmation")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *purge && *keepConfig {
		return fmt.Errorf("cannot specify both --purge and --keep-config")
	}
	if runtime.GOOS == "windows" {
		return fmt.Errorf("native Windows uninstall is not supported; run uninstall.ps1 from PowerShell or run 'remote-cli-harness uninstall' inside WSL2")
	}

	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return fmt.Errorf("cannot determine home directory")
	}

	exePath, _ := os.Executable()
	opts := uninstallOptions{
		purge:          *purge,
		keepConfig:     *keepConfig,
		keepSTT:        *keepSTT,
		nonInteractive: *nonInteractive,
		homeDir:        home,
		installDir:     envOrDefault("INSTALL_DIR", filepath.Join(home, ".local", "lib", "remote-cli-harness")),
		linkDir:        envOrDefault("LINK_DIR", filepath.Join(home, ".local", "bin")),
		configDir:      envOrDefault("CONFIG_DIR", filepath.Join(home, ".config", "remote-cli-harness")),
		srcDir:         filepath.Join(home, ".local", "src", "remote-cli-harness"),
		executablePath: exePath,
		dockerEnvPath:  "/.dockerenv",
		isTerminal:     stdinIsTerminal(),
		stdin:          os.Stdin,
		stdout:         os.Stdout,
		runCmd: func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		},
		lookPath: exec.LookPath,
	}
	return executeUninstall(ctx, opts)
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func executeUninstall(ctx context.Context, opts uninstallOptions) error {
	if opts.dockerEnvPath != "" {
		if _, err := os.Stat(opts.dockerEnvPath); err == nil {
			return fmt.Errorf("running inside Docker; remove from the host with: docker compose down -v")
		}
	}

	out := opts.stdout
	if out == nil {
		out = io.Discard
	}

	stopAndRemoveSystemdService(ctx, opts, out)
	removeHarnessBinaries(opts, out)

	if !opts.keepSTT {
		removeSTTArtifacts(opts, out)
	}

	removeConfigAndSource(opts, out)
	return nil
}

func stopAndRemoveSystemdService(ctx context.Context, opts uninstallOptions, out io.Writer) {
	serviceFile := filepath.Join(opts.homeDir, ".config", "systemd", "user", "remote-cli-harness.service")
	_, serviceFileErr := os.Stat(serviceFile)
	hasSystemctl := opts.lookPath != nil
	if hasSystemctl {
		_, err := opts.lookPath("systemctl")
		hasSystemctl = err == nil
	}

	if hasSystemctl && opts.runCmd != nil {
		if err := opts.runCmd(ctx, "systemctl", "--user", "show-environment"); err == nil {
			_ = opts.runCmd(ctx, "systemctl", "--user", "disable", "--now", "remote-cli-harness.service")
			_ = os.Remove(serviceFile)
			_ = opts.runCmd(ctx, "systemctl", "--user", "daemon-reload")
			fmt.Fprintln(out, "[remote-cli-harness] Removed systemd user service.")
			return
		}
	}

	if serviceFileErr == nil {
		if err := os.Remove(serviceFile); err == nil {
			fmt.Fprintf(out, "[remote-cli-harness] Removed service file at %s.\n", serviceFile)
		}
	}
}

func removeHarnessBinaries(opts uninstallOptions, out io.Writer) {
	linkPath := filepath.Join(opts.linkDir, "remote-cli-harness")
	binPath := filepath.Join(opts.installDir, "remote-cli-harness")

	_ = os.Remove(linkPath)
	_ = os.Remove(binPath)
	_ = os.Remove(opts.installDir) // only removes if empty

	if opts.executablePath != "" {
		cleanedExe := filepath.Clean(opts.executablePath)
		if cleanedExe != filepath.Clean(linkPath) && cleanedExe != filepath.Clean(binPath) {
			if _, err := os.Stat(cleanedExe); err == nil {
				_ = os.Remove(cleanedExe)
			}
		}
	}

	fmt.Fprintf(out, "[remote-cli-harness] Removed binary at %s.\n", binPath)
}

func removeSTTArtifacts(opts uninstallOptions, out io.Writer) {
	sttBin := filepath.Join(opts.linkDir, "typhoon-asr")
	sttData := filepath.Join(opts.homeDir, ".local", "share", "typhoon-asr")
	_ = os.Remove(sttBin)
	_ = os.RemoveAll(sttData)

	envPath := filepath.Join(opts.configDir, ".env")
	stripEnvKeys(envPath, []string{"STT_BIN", "STT_MODEL", "STT_KEYWORDS", "STT_CHUNK_SECONDS", "STT_CMD"})
	fmt.Fprintln(out, "[remote-cli-harness] Removed typhoon-asr binary, models, and STT settings.")
}

func stripEnvKeys(envPath string, keys []string) {
	data, err := os.ReadFile(envPath)
	if err != nil {
		return
	}
	drop := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		drop[k] = struct{}{}
	}
	lines := strings.Split(string(data), "\n")
	kept := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if k, _, ok := strings.Cut(trimmed, "="); ok {
				if _, shouldDrop := drop[strings.TrimSpace(k)]; shouldDrop {
					changed = true
					continue
				}
			}
		}
		kept = append(kept, line)
	}
	if !changed {
		return
	}
	_ = os.WriteFile(envPath, []byte(strings.Join(kept, "\n")), 0o600)
}

func removeConfigAndSource(opts uninstallOptions, out io.Writer) {
	if _, err := os.Stat(opts.configDir); err == nil {
		shouldRemove := opts.purge
		if !opts.purge && !opts.keepConfig && !opts.nonInteractive && opts.isTerminal && opts.stdin != nil {
			fmt.Fprintf(out, "Remove config at %s too? [Y/n]: ", opts.configDir)
			reader := bufio.NewReader(opts.stdin)
			answer, _ := reader.ReadString('\n')
			answer = strings.TrimSpace(answer)
			shouldRemove = answer == "" || strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
		}
		if shouldRemove {
			_ = os.RemoveAll(opts.configDir)
			fmt.Fprintf(out, "[remote-cli-harness] Removed config at %s.\n", opts.configDir)
		} else {
			fmt.Fprintf(out, "[remote-cli-harness] Config kept at %s (pass --purge to remove it too).\n", opts.configDir)
		}
	}

	if opts.purge && opts.srcDir != "" {
		if _, err := os.Stat(opts.srcDir); err == nil {
			_ = os.RemoveAll(opts.srcDir)
			fmt.Fprintf(out, "[remote-cli-harness] Removed source directory at %s.\n", opts.srcDir)
		}
	}
}
