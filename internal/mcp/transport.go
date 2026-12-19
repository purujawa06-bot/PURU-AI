package mcp

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type transportBuild struct {
	transport sdk.Transport
	cmd       *exec.Cmd
}

func buildTransport(cfg ServerConfig, workspace, configDir string) (*transportBuild, error) {
	switch cfg.NormalizedTransport() {
	case TransportStdio:
		return buildStdio(cfg, workspace, configDir)
	case TransportHTTP:
		return &transportBuild{transport: &sdk.StreamableClientTransport{
			Endpoint:   expandVars(cfg.URL, workspace, configDir),
			HTTPClient: &http.Client{Timeout: 0}, // per-call context controls timeout
			// PURU only needs request/response (list/call). The standalone GET
			// SSE stream is optional in the spec, and servers that reject the
			// client's reconnect GET with 409 make the SDK kill the whole
			// logical session ("standalone SSE stream: Conflict"). Skipping it
			// avoids that failure; tool results still arrive on POST responses.
			DisableStandaloneSSE: true,
		}}, nil
	case TransportSSE:
		return &transportBuild{transport: &sdk.SSEClientTransport{
			Endpoint:   expandVars(cfg.URL, workspace, configDir),
			HTTPClient: &http.Client{Timeout: 0},
		}}, nil
	default:
		return nil, fmt.Errorf("unsupported transport %q", cfg.Transport)
	}
}

func buildStdio(cfg ServerConfig, workspace, configDir string) (*transportBuild, error) {
	command := expandVars(cfg.Command, workspace, configDir)
	if strings.TrimSpace(command) == "" {
		return nil, fmt.Errorf("stdio command is empty")
	}
	args := make([]string, 0, len(cfg.Args))
	for _, a := range cfg.Args {
		args = append(args, expandVars(a, workspace, configDir))
	}

	// Resolve launcher.
	resolved := command
	if lp, err := exec.LookPath(command); err == nil {
		resolved = lp
	} else if runtime.GOOS == "windows" {
		// try common extensions
		for _, ext := range []string{".cmd", ".exe", ".bat"} {
			if lp, err := exec.LookPath(command + ext); err == nil {
				resolved = lp
				break
			}
		}
	}

	cmd := buildCommand(resolved, args)

	// cwd
	cwd := strings.TrimSpace(expandVars(cfg.Cwd, workspace, configDir))
	if cwd == "" {
		cwd = strings.TrimSpace(workspace)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}

	// env: inherit + overrides
	env := os.Environ()
	for k, v := range cfg.Env {
		env = append(env, k+"="+expandVars(v, workspace, configDir))
	}
	// Ensure workspace is visible to servers that care.
	if strings.TrimSpace(workspace) != "" {
		env = append(env, "PURU_WORKSPACE="+workspace)
	}
	cmd.Env = env

	hideWindow(cmd)
	return &transportBuild{transport: &sdk.CommandTransport{Command: cmd}, cmd: cmd}, nil
}

func buildCommand(resolved string, args []string) *exec.Cmd {
	lower := strings.ToLower(resolved)
	base := strings.ToLower(filepath.Base(resolved))
	// On Windows, .cmd/.bat must be run via cmd.exe.
	if runtime.GOOS == "windows" && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")) {
		all := append([]string{"/c", resolved}, args...)
		return exec.Command("cmd.exe", all...)
	}
	// Also handle bare names that resolve to cmd scripts on Windows.
	if runtime.GOOS == "windows" && (base == "npx" || base == "npm" || base == "pnpx" || base == "yarn") {
		all := append([]string{"/c", resolved}, args...)
		return exec.Command("cmd.exe", all...)
	}
	return exec.Command(resolved, args...)
}

func expandVars(s, workspace, configDir string) string {
	if s == "" {
		return s
	}
	home, _ := os.UserHomeDir()
	r := strings.NewReplacer(
		"${WORKSPACE}", workspace,
		"${HOME}", home,
		"${CONFIG_DIR}", configDir,
		"${PWD}", workspace,
	)
	s = r.Replace(s)
	// Expand ${ENV} from process env.
	s = os.Expand(s, func(key string) string {
		switch key {
		case "WORKSPACE":
			return workspace
		case "HOME":
			return home
		case "CONFIG_DIR":
			return configDir
		case "PWD":
			return workspace
		default:
			return os.Getenv(key)
		}
	})
	return s
}
