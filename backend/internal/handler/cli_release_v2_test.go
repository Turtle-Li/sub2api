package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderCLIInstallSHV2HardeningAndPOSIXSyntax(t *testing.T) {
	script := renderCLIInstallSH("https://api.example.com", "2.0.0")
	for _, want := range []string{
		`HOME_DIR="${HOME:-}"`,
		`DOWNLOADER="busybox-wget"`,
		`DOWNLOADER="gnu-wget"`,
		`openssl dgst -sha256`,
		`mktemp -d "${INSTALL_DIR}/.ttapi-install.XXXXXX"`,
		`refusing insecure BASE_URL`,
		`INSTALLED_BIN="${INSTALL_DIR}/ttapi"`,
	} {
		require.Contains(t, script, want)
	}
	require.NotContains(t, strings.ToLower(script), "sub2")
	require.NotContains(t, script, "--no-check-certificate")
	require.NotContains(t, script, "curl -k")

	shPath, err := exec.LookPath("sh")
	if err != nil {
		return
	}
	cmd := exec.Command(shPath, "-n")
	cmd.Stdin = strings.NewReader(script)
	out, syntaxErr := cmd.CombinedOutput()
	require.NoError(t, syntaxErr, "install.sh failed POSIX sh -n syntax check: %s", string(out))

	// P2-06: verify http://localhost.example.org is strictly rejected at runtime!
	rejectCmd := exec.Command(shPath)
	rejectCmd.Stdin = strings.NewReader(renderCLIInstallSH("http://localhost.example.org", "2.0.0"))
	rejectCmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	rejectOut, rejectErr := rejectCmd.CombinedOutput()
	require.Error(t, rejectErr, "http://localhost.example.org must be rejected; out=%s", string(rejectOut))
	require.Contains(t, string(rejectOut), "refusing insecure BASE_URL")

	// P1-02: end-to-end BusyBox-style wget test (rejects --max-redirect) with no curl on PATH.
	if runtime.GOOS == "windows" {
		return
	}
	payload := []byte("#!/bin/sh\necho 'ttapi 2.0.0'\n")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ".sha256"):
			_, _ = w.Write([]byte(sumHex + "  ttapi\n"))
		case strings.Contains(r.URL.Path, "/cli/downloads/ttapi-"):
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Build a minimal isolated PATH directory containing a strict BusyBox-like wget shim
	// (no curl, fails immediately if --max-redirect is passed) plus standard POSIX utilities.
	shimDir := t.TempDir()
	installDir := filepath.Join(t.TempDir(), "bin")
	realCurl, curlErr := exec.LookPath("curl")
	if curlErr != nil {
		return
	}
	// BusyBox wget shim delegates actual localhost transfer to real curl ONLY when no GNU-only flags are passed.
	wgetShim := "#!/bin/sh\n" +
		"for arg in \"$@\"; do\n" +
		"  case \"$arg\" in\n" +
		"    --version) echo 'BusyBox v1.36.1 multi-call binary'; exit 1 ;;\n" +
		"    --max-redirect*|--https-only) echo \"wget: unrecognized option: $arg\" >&2; exit 1 ;;\n" +
		"  esac\n" +
		"done\n" +
		"dest=''; url=''\n" +
		"while [ $# -gt 0 ]; do\n" +
		"  case \"$1\" in\n" +
		"    -q) shift ;;\n" +
		"    -O) dest=\"$2\"; shift 2 ;;\n" +
		"    *) url=\"$1\"; shift ;;\n" +
		"  esac\n" +
		"done\n" +
		"exec " + realCurl + " -fsS \"$url\" -o \"$dest\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(shimDir, "wget"), []byte(wgetShim), 0o755))
	for _, tool := range []string{"uname", "tr", "awk", "head", "mkdir", "mktemp", "rm", "chmod", "mv", "grep", "shasum", "sha256sum", "openssl"} {
		if p, lookErr := exec.LookPath(tool); lookErr == nil {
			_ = os.Symlink(p, filepath.Join(shimDir, tool))
		}
	}

	bbCmd := exec.Command(shPath)
	bbCmd.Stdin = strings.NewReader(renderCLIInstallSH(srv.URL, "2.0.0"))
	bbCmd.Env = []string{
		"PATH=" + shimDir,
		"TTAPI_INSTALL_DIR=" + installDir,
		// Deliberately unset HOME to test no-HOME container install too!
	}
	bbOut, bbErr := bbCmd.CombinedOutput()
	require.NoError(t, bbErr, "BusyBox-wget + no-HOME install failed: %s", string(bbOut))
	require.Contains(t, string(bbOut), "via busybox-wget")
	require.Contains(t, string(bbOut), "ttapi 2.0.0")
}
