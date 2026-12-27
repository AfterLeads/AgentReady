package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const testVersion = "0.0.0-test"

var (
	distOnce sync.Once
	distDir  string
	distErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if distDir != "" {
		_ = os.RemoveAll(distDir)
	}
	os.Exit(code)
}

// releaseFiles builds the release set once for every test that needs it. Building six platforms takes a while, so
// -short skips the tests that need it.
func releaseFiles(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds every platform's release archive")
	}
	distOnce.Do(func() {
		root, err := repoRoot()
		if err != nil {
			distErr = err
			return
		}
		if distDir, distErr = os.MkdirTemp("", "agentready-dist-"); distErr != nil {
			return
		}
		wd, _ := os.Getwd()
		if distErr = os.Chdir(root); distErr != nil {
			return
		}
		defer func() { _ = os.Chdir(wd) }()
		distErr = distTo(distDir, testVersion)
	})
	if distErr != nil {
		t.Fatal(distErr)
	}
	return distDir
}

func TestAR_AC_00122_TheReleaseBuildPassesTheScanAndShipsChecksumsAndABillOfMaterials(t *testing.T) {
	dir := releaseFiles(t)
	t.Chdir("../..")
	// The scan's dependency half runs here. Its vulnerability half (govulncheck) needs the tool and the network, so
	// the build server's own govulncheck step and the dist command cover it rather than this test.
	if err := checkDeps(); err != nil {
		t.Fatalf("release scan: %v", err)
	}
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			t.Fatalf("SHA256SUMS line %q", l)
		}
		listed[f[1]] = f[0]
	}
	if len(listed) != len(platforms) {
		t.Fatalf("SHA256SUMS lists %d archives, want %d", len(listed), len(platforms))
	}
	for _, p := range platforms {
		name := fmt.Sprintf("agentready_%s_%s_%s", testVersion, p[0], p[1])
		archive := name + ".tar.gz"
		if p[0] == "windows" {
			archive = name + ".zip"
		}
		got, err := fileSHA(filepath.Join(dir, archive))
		if err != nil {
			t.Fatal(err)
		}
		if listed[archive] != got {
			t.Errorf("%s: SHA256SUMS says %q, the file is %s", archive, listed[archive], got)
		}
		for _, want := range []string{"LICENSE", "LICENSE-0BSD", "README.md"} {
			if _, ok := archiveSizes(t, filepath.Join(dir, archive))[name+"/"+want]; !ok {
				t.Errorf("%s has no %s", archive, want)
			}
		}
	}
	var bom struct {
		BomFormat  string `json:"bomFormat"`
		Components []struct {
			Name     string `json:"name"`
			Version  string `json:"version"`
			Purl     string `json:"purl"`
			Licenses []any  `json:"licenses"`
		} `json:"components"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "sbom.cdx.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &bom); err != nil || bom.BomFormat != "CycloneDX" || len(bom.Components) == 0 {
		t.Fatalf("bill of materials: %v %+v", err, bom)
	}
	for _, c := range bom.Components {
		if c.Version == "" || !strings.HasPrefix(c.Purl, "pkg:golang/") || len(c.Licenses) == 0 {
			t.Errorf("bill of materials entry without version, purl or licence: %+v", c)
		}
	}
}

func TestAR_AC_00181_EachPlatformBinaryIsWithinTheSizeBudget(t *testing.T) {
	dir := releaseFiles(t)
	for _, p := range platforms {
		name := fmt.Sprintf("agentready_%s_%s_%s", testVersion, p[0], p[1])
		archive, bin := name+".tar.gz", name+"/agentready"
		if p[0] == "windows" {
			archive, bin = name+".zip", name+"/agentready.exe"
		}
		size, ok := archiveSizes(t, filepath.Join(dir, archive))[bin]
		if !ok {
			t.Fatalf("%s has no %s", archive, bin)
		}
		if size <= 0 || size > maxBinary {
			t.Errorf("%s is %d bytes; the budget is %d", bin, size, maxBinary)
		}
	}
}

// archiveSizes lists the files of a .tar.gz or .zip with their sizes.
func archiveSizes(t *testing.T, path string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	if strings.HasSuffix(path, ".zip") {
		z, err := zip.OpenReader(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = z.Close() }()
		for _, f := range z.File {
			out[f.Name] = int64(f.UncompressedSize64)
		}
		return out
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out[h.Name] = h.Size
	}
}

// installRelease runs scripts/install.sh against the release files in dir, served as file:// addresses.
func installRelease(t *testing.T, dir, into string) (string, error) {
	t.Helper()
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", filepath.Join(root, "scripts", "install.sh"), "--version", testVersion, "--dir", into)
	// A home folder of its own: the script adds its folder to PATH in the startup files it finds there.
	cmd.Env = append(os.Environ(), "AGENTREADY_BASE_URL=file://"+filepath.ToSlash(dir), "HOME="+t.TempDir(), "ZDOTDIR=",
		"XDG_CONFIG_HOME=", "XDG_DATA_HOME=", "AGENTREADY_HOME=", "GITHUB_PATH=")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestTheInstallScriptChecksTheChecksumBeforeInstalling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for Linux and macOS")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		if _, err := exec.LookPath("wget"); err != nil {
			t.Skip("needs curl or wget")
		}
	}
	if (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") || (runtime.GOOS != "linux" && runtime.GOOS != "darwin") {
		t.Skip("no release archive for this platform")
	}
	release := releaseFiles(t)

	into := filepath.Join(t.TempDir(), "bin")
	out, err := installRelease(t, release, into)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Checksum verified") || !strings.Contains(out, testVersion) {
		t.Fatalf("install output:\n%s", out)
	}
	if v, err := exec.Command(filepath.Join(into, "agentready"), "version").Output(); err != nil || !strings.Contains(string(v), testVersion) {
		t.Fatalf("installed binary: %v %q", err, v)
	}

	// A tampered archive is refused and nothing is installed.
	tampered := t.TempDir()
	for _, f := range []string{"SHA256SUMS", fmt.Sprintf("agentready_%s_%s_%s.tar.gz", testVersion, runtime.GOOS, runtime.GOARCH)} {
		b, err := os.ReadFile(filepath.Join(release, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f, ".tar.gz") {
			b = append(b, 0)
		}
		if err := os.WriteFile(filepath.Join(tampered, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	into = filepath.Join(t.TempDir(), "bin")
	out, err = installRelease(t, tampered, into)
	if err == nil || !strings.Contains(out, "checksum mismatch") {
		t.Fatalf("a tampered archive was accepted: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(into, "agentready")); !os.IsNotExist(err) {
		t.Fatalf("a binary was installed from a tampered archive: %v", err)
	}
}
