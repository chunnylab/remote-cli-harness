package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

const (
	defaultRepoURL  = "https://github.com/chunnylab/remote-cli-harness.git"
	latestCommitAPI = "https://api.github.com/repos/chunnylab/remote-cli-harness/commits/main"
	archiveTarURL   = "https://github.com/chunnylab/remote-cli-harness/archive/refs/heads/main.tar.gz"
)

// buildCommit may be injected at build time via:
// -ldflags "-X main.buildCommit=<short-sha>"
var buildCommit = ""

func currentCommit() string {
	if c := strings.TrimSpace(buildCommit); c != "" && c != "dev" {
		return shortSHA(c)
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && strings.TrimSpace(s.Value) != "" {
				return shortSHA(s.Value)
			}
		}
	}
	return "dev"
}

func shortSHA(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func fetchLatestCommit(ctx context.Context, client *http.Client, apiURL string) (string, error) {
	if apiURL == "" {
		apiURL = latestCommitAPI
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github.sha")
	req.Header.Set("User-Agent", "remote-cli-harness")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return "", err
	}
	sha := shortSHA(string(b))
	if sha == "" {
		return "", fmt.Errorf("empty sha response")
	}
	return sha, nil
}

func (a *App) versionStatusLine(ctx context.Context) string {
	cur := currentCommit()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	latest, err := fetchLatestCommit(cctx, a.httpClient, "")
	if err != nil || latest == "" {
		return cur
	}
	if cur != "dev" && cur == latest {
		return fmt.Sprintf("%s (up to date)", cur)
	}
	if cur == "dev" {
		return fmt.Sprintf("dev (latest: %s, run 'remote-cli-harness update')", latest)
	}
	return fmt.Sprintf("%s (update available: %s, run 'remote-cli-harness update')", cur, latest)
}

func defaultSourceDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "src", "remote-cli-harness")
}

func runUpdate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	force := fs.Bool("force", false, "Rebuild and restart even if already on the latest commit")
	withStt := fs.Bool("with-stt", false, "Also run install-stt.sh during update")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if _, err := os.Stat("/.dockerenv"); err == nil {
		return fmt.Errorf("running inside Docker; update from the host with: docker compose pull && docker compose up -d --build")
	}

	cur := currentCommit()
	latest, err := fetchLatestCommit(ctx, &http.Client{Timeout: 8 * time.Second}, "")
	if err == nil && !*force && cur != "dev" && cur == latest {
		fmt.Printf("Already up to date (%s).\n", cur)
		return nil
	}

	var installArgs []string
	installArgs = append(installArgs, "--non-interactive")
	if *withStt {
		installArgs = append(installArgs, "--with-stt")
	}

	if _, err := exec.LookPath("git"); err == nil {
		srcDir := defaultSourceDir()
		if srcDir == "" {
			return fmt.Errorf("cannot determine home directory")
		}
		if err := os.MkdirAll(filepath.Dir(srcDir), 0o755); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(srcDir, ".git")); err == nil {
			fmt.Printf("Updating source in %s...\n", srcDir)
			pull := exec.CommandContext(ctx, "git", "-C", srcDir, "pull", "--ff-only")
			pull.Stdout = os.Stdout
			pull.Stderr = os.Stderr
			if err := pull.Run(); err != nil {
				return fmt.Errorf("git pull: %w", err)
			}
		} else {
			fmt.Printf("Cloning repository into %s...\n", srcDir)
			clone := exec.CommandContext(ctx, "git", "clone", defaultRepoURL, srcDir)
			clone.Stdout = os.Stdout
			clone.Stderr = os.Stderr
			if err := clone.Run(); err != nil {
				return fmt.Errorf("git clone: %w", err)
			}
		}
		return runInstallerScript(ctx, filepath.Join(srcDir, "install.sh"), installArgs)
	}

	// Fallback when git is not installed: download main.tar.gz and extract to a temp dir.
	tmpDir, err := os.MkdirTemp("", "remote-cli-harness-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	fmt.Println("Downloading latest source archive...")
	dl := exec.CommandContext(ctx, "bash", "-c",
		fmt.Sprintf("curl -fsSL %q | tar -xz -C %q", archiveTarURL, tmpDir))
	dl.Stdout = os.Stdout
	dl.Stderr = os.Stderr
	if err := dl.Run(); err != nil {
		return fmt.Errorf("download archive: %w", err)
	}
	return runInstallerScript(ctx, filepath.Join(tmpDir, "remote-cli-harness-main", "install.sh"), installArgs)
}

func runInstallerScript(ctx context.Context, scriptPath string, args []string) error {
	if err := os.Chmod(scriptPath, 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, scriptPath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
