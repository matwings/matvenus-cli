package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const firstVersion = "0.1.0-rc.1"
const secondVersion = "0.1.0-rc.2"

func put(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func testKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "temporary-test-signing-key.pem")
	put(t, path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600)
	return key, path
}
func signManifest(t *testing.T, dir string, key *rsa.PrivateKey, text string) {
	t.Helper()
	data := []byte(text)
	digest := sha256.Sum256(data)
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "SHA256SUMS"), data, 0644)
	put(t, filepath.Join(dir, "SHA256SUMS.sig"), signature, 0644)
}
func binaryName(version string) string {
	name := "matvenus-" + version + "-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}
func nativeBinary(t *testing.T, version string) []byte {
	t.Helper()
	if dir := os.Getenv("MATVENUS_TEST_RELEASE_BINARIES"); dir != "" {
		return read(t, filepath.Join(dir, binaryName(version)))
	}
	if _, err := os.Stat(goExecutable()); err != nil {
		t.Fatal("Native installer tests require Go or explicit prepared test binaries")
	}
	path := filepath.Join(t.TempDir(), binaryName(version))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, goExecutable(), "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version="+version, "-o", path, "./cmd/matvenus")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Build native fixture: %v: %s", err, out)
	}
	return read(t, path)
}
func installerFixture(t *testing.T, key *rsa.PrivateKey, version string, data []byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	public, xml, err := publicValues(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	name := "install.sh"
	if runtime.GOOS == "windows" {
		name = "install.ps1"
	}
	template, err := templates.ReadFile("assets/" + name)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(strings.ReplaceAll(string(template), "@@PUBLIC_KEY_PEM@@", strings.TrimSpace(public)), "@@PUBLIC_KEY_XML@@", xml)
	path := filepath.Join(dir, name)
	put(t, path, []byte(script), 0755)
	put(t, filepath.Join(dir, binaryName(version)), data, 0755)
	digest := sha256.Sum256(data)
	signManifest(t, dir, key, hex.EncodeToString(digest[:])+"  "+binaryName(version)+"\n")
	return dir, path
}
func runInstaller(t *testing.T, script, source, install, home, version string, online, path bool, extraEnv ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		args := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script, "-Version", version, "-InstallDir", install}
		if online {
			args = append(args, "-BaseUrl", source)
		} else {
			args = append(args, "-ReleaseDir", source)
		}
		if path {
			args = append(args, "-UpdatePath")
		}
		cmd = exec.CommandContext(ctx, "powershell.exe", args...)
	} else {
		args := []string{script, "--version", version, "--install-dir", install}
		if online {
			args = append(args, "--base-url", source)
		} else {
			args = append(args, "--release-dir", source)
		}
		if path {
			args = append(args, "--update-path")
		}
		cmd = exec.CommandContext(ctx, "sh", args...)
	}
	cmd.Env = append(os.Environ(), "HOME="+home, "SHELL=/bin/sh", "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "APPDATA="+home, "LOCALAPPDATA="+home)
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
func requireVersion(t *testing.T, path, version string) {
	t.Helper()
	out, err := exec.Command(path, "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "MatwingsVenus Open Platform CLI "+version {
		t.Fatalf("Installed version: %q, %v", out, err)
	}
	out, err = exec.Command(path, "--json", "--version").CombinedOutput()
	var report struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(out, &report) != nil || report.Name != "matvenus" || report.Version != version {
		t.Fatalf("Installed JSON version: %q, %v", out, err)
	}
}
func TestInstallerSignedUpgradeRollbackAndFailurePreservation(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("Unsupported native installer platform")
	}
	key, _ := testKey(t)
	first := nativeBinary(t, firstVersion)
	second := nativeBinary(t, secondVersion)
	home := t.TempDir()
	install := filepath.Join(home, "用户's bin")
	target := filepath.Join(install, "matvenus")
	if runtime.GOOS == "windows" {
		t.Setenv("OS", "")
		t.Setenv("PROCESSOR_ARCHITECTURE", "")
		t.Setenv("PROCESSOR_ARCHITEW6432", "")
		target += ".exe"
	}
	// The installer only owns the executable and the explicitly requested PATH line.
	stateDir := filepath.Join(home, ".config", "matvenus")
	if runtime.GOOS == "darwin" {
		stateDir = filepath.Join(home, "Library", "Application Support", "matvenus")
	}
	if runtime.GOOS == "windows" {
		stateDir = filepath.Join(home, "matvenus")
	}
	var stateFiles []string
	for _, name := range []string{"config.json", "credentials/origin.json", "submissions/intent.json", "submissions/receipt.json"} {
		path := filepath.Join(stateDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		put(t, path, []byte("preserve-config-key-and-submission-identities"), 0600)
		stateFiles = append(stateFiles, path)
	}
	for _, step := range []struct {
		version string
		data    []byte
	}{{firstVersion, first}, {firstVersion, first}, {secondVersion, second}, {firstVersion, first}} {
		dir, script := installerFixture(t, key, step.version, step.data)
		out, err := runInstaller(t, script, dir, install, home, step.version, false, runtime.GOOS != "windows")
		if err != nil || out != target {
			t.Fatalf("Install %s: %v: %s", step.version, err, out)
		}
		requireVersion(t, target, step.version)
	}
	for _, path := range stateFiles {
		if string(read(t, path)) != "preserve-config-key-and-submission-identities" {
			t.Fatal("Installer changed client state")
		}
	}
	if runtime.GOOS != "windows" {
		profile := string(read(t, filepath.Join(home, ".profile")))
		if strings.Count(profile, "# MatwingsVenus CLI") != 1 {
			t.Fatalf("PATH update was not idempotent: %q", profile)
		}
		cmd := exec.Command("sh", "-c", ". \"$HOME/.profile\"; command -v matvenus")
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != target {
			t.Fatalf("PATH quoting failed: %v: %s", err, out)
		}
	}
	for _, failure := range []string{"signature", "digest", "version", "missing-version", "duplicate-version", "wrong-signer", "nonzero-probe", "target-directory", "path-write", "unsafe-source"} {
		t.Run(failure, func(t *testing.T) {
			dir, script := installerFixture(t, key, secondVersion, second)
			requested := secondVersion
			manifest := string(read(t, filepath.Join(dir, "SHA256SUMS")))
			updatePath := false
			online := false
			source := dir
			switch failure {
			case "signature":
				put(t, filepath.Join(dir, "SHA256SUMS"), []byte(manifest+"\n"), 0644)
			case "digest":
				put(t, filepath.Join(dir, binaryName(secondVersion)), append(append([]byte{}, second...), 'x'), 0755)
			case "version":
				put(t, filepath.Join(dir, binaryName(secondVersion)), first, 0755)
				hash := sha256.Sum256(first)
				signManifest(t, dir, key, hex.EncodeToString(hash[:])+"  "+binaryName(secondVersion)+"\n")
			case "missing-version":
				requested = "0.9.0"
			case "duplicate-version":
				signManifest(t, dir, key, manifest+manifest)
			case "wrong-signer":
				other, _ := testKey(t)
				signManifest(t, dir, other, manifest)
			case "nonzero-probe":
				if runtime.GOOS == "windows" {
					t.Skip("Shell process probe fixture")
				}
				data := []byte("#!/bin/sh\nprintf '%s\\n' 'MatwingsVenus Open Platform CLI " + secondVersion + "'\nexit 5\n")
				put(t, filepath.Join(dir, binaryName(secondVersion)), data, 0755)
				hash := sha256.Sum256(data)
				signManifest(t, dir, key, hex.EncodeToString(hash[:])+"  "+binaryName(secondVersion)+"\n")
			case "target-directory":
				if err := os.Rename(target, target+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
				defer func() { os.RemoveAll(target); os.Rename(target+".saved", target) }()
			case "path-write":
				if runtime.GOOS == "windows" {
					t.Skip("Windows PATH registry validation has a separate opt-in test")
				}
				profile := filepath.Join(home, ".profile")
				if err := os.Rename(profile, profile+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(profile, 0700); err != nil {
					t.Fatal(err)
				}
				defer func() { os.RemoveAll(profile); os.Rename(profile+".saved", profile) }()
				updatePath = true
			case "unsafe-source":
				online, source = true, "http://127.0.0.1:1/releases"
			}
			if out, err := runInstaller(t, script, source, install, home, requested, online, updatePath); err == nil {
				t.Fatalf("Bad release installed: %s", out)
			}
			if failure != "target-directory" {
				requireVersion(t, target, firstVersion)
			}
			stages, err := filepath.Glob(filepath.Join(install, ".matvenus*"))
			if err != nil || len(stages) != 0 {
				t.Fatalf("Staging leaked: %v, %v", stages, err)
			}
		})
	}
}
func TestInstallerHTTPSAndDowngradeRejection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows HTTPS native trust-store probe remains a release gate")
	}
	key, _ := testKey(t)
	dir, script := installerFixture(t, key, firstVersion, nativeBinary(t, firstVersion))
	home := t.TempDir()
	install := filepath.Join(home, "bin")
	server := httptest.NewTLSServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "fixture-ca.pem")
	put(t, ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600)
	out, err := runInstaller(t, script, server.URL, install, home, firstVersion, true, false, "CURL_CA_BUNDLE="+ca)
	if err != nil {
		t.Fatalf("HTTPS installer: %v: %s", err, out)
	}
	requireVersion(t, filepath.Join(install, "matvenus"), firstVersion)
	downgrade := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/untrusted", http.StatusFound)
	}))
	defer downgrade.Close()
	put(t, ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: downgrade.Certificate().Raw}), 0600)
	if out, err = runInstaller(t, script, downgrade.URL, install, home, firstVersion, true, false, "CURL_CA_BUNDLE="+ca); err == nil {
		t.Fatalf("Accepted HTTPS downgrade: %s", out)
	}
	requireVersion(t, filepath.Join(install, "matvenus"), firstVersion)
}
func TestReleaseModuleGoVersion(t *testing.T) {
	for _, lineEnding := range []struct{ name, value string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		t.Run(lineEnding.name, func(t *testing.T) {
			mod := strings.Join([]string{"module example.com/cli", "", "go 1.27.2", ""}, lineEnding.value)
			if got := moduleGoVersion([]byte(mod)); got != "1.27.2" {
				t.Fatalf("Go directive = %q, want 1.27.2", got)
			}
		})
	}
}

func TestReleaseBuildSignedFiveTargetsAndPreparedValidation(t *testing.T) {
	if os.Getenv("MATVENUS_TEST_RELEASE_BINARIES") != "" {
		t.Skip("Isolated runtime has no Go/Git; release builds are tested on the build host")
	}
	key, keyPath := testKey(t)
	output := filepath.Join(t.TempDir(), "release")
	o := options{version: firstVersion, source: "../..", output: output, key: keyPath}
	if err := build(o); err != nil {
		t.Fatal(err)
	}
	manifest := read(t, filepath.Join(output, "SHA256SUMS"))
	digest := sha256.Sum256(manifest)
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], read(t, filepath.Join(output, "SHA256SUMS.sig"))); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(manifest)), "\n") {
		parts := strings.Split(line, "  ")
		if len(parts) != 2 {
			t.Fatalf("Invalid checksum line %q", line)
		}
		actual, _, err := fileHash(filepath.Join(output, parts[1]))
		if err != nil || actual != parts[0] {
			t.Fatalf("Digest mismatch for %s", parts[1])
		}
	}
	var meta provenance
	if err := json.Unmarshal(read(t, filepath.Join(output, "release.json")), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Version != firstVersion || len(meta.Artifacts) != 5 || meta.NativeRuntime != "NOT_RUN" || meta.PlatformSigning != "NOT_RUN" || len(meta.GitCommit) != 40 {
		t.Fatalf("Invalid provenance: %+v", meta)
	}
	for _, artifact := range meta.Artifacts {
		if err := verifyBinary(filepath.Join(output, artifact.Filename), firstVersion, artifact.OS, artifact.Arch, "1.27.2"); err != nil {
			t.Fatal(err)
		}
		t.Logf("Signed target %s/%s version=%s bytes=%d sha256=%s", artifact.OS, artifact.Arch, meta.Version, artifact.Size, artifact.SHA256)
	}
	requireVersion(t, filepath.Join(output, binaryName(firstVersion)), firstVersion)
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 13 {
		t.Fatalf("Unexpected release artifacts: %d, %v", len(entries), err)
	}
	if !strings.Contains(string(read(t, filepath.Join(output, "LICENSE"))), "MIT License") {
		t.Fatal("Release LICENSE missing MIT License text")
	}
	if !strings.Contains(string(read(t, filepath.Join(output, "THIRD_PARTY_NOTICES.txt"))), "Apache License") {
		t.Fatal("Release THIRD_PARTY_NOTICES.txt missing expected notices")
	}
	if !strings.Contains(string(manifest), "  LICENSE\n") || !strings.Contains(string(manifest), "  THIRD_PARTY_NOTICES.txt\n") {
		t.Fatal("Release manifest missing license or third-party notice entries")
	}
	for _, entry := range entries {
		if strings.Contains(string(read(t, filepath.Join(output, entry.Name()))), "PRIVATE KEY") {
			t.Fatal("Signing private key leaked into release")
		}
	}
	if err := build(o); err == nil {
		t.Fatal("Existing release output overwritten")
	}
	o.output, o.binaries = filepath.Join(t.TempDir(), "prepared-release"), output
	if err := build(o); err != nil {
		t.Fatal(err)
	}
	var preparedMeta provenance
	if err := json.Unmarshal(read(t, filepath.Join(o.output, "release.json")), &preparedMeta); err != nil || preparedMeta.BinarySource != "external_prepared" {
		t.Fatal("Prepared binary provenance must remain distinct from checkout builds")
	}
	o.output, o.version = filepath.Join(t.TempDir(), "wrong-release"), secondVersion
	// A renamed old binary cannot be published as a newer fixed version.
	prepared := t.TempDir()
	for _, artifact := range meta.Artifacts {
		put(t, filepath.Join(prepared, strings.Replace(artifact.Filename, firstVersion, secondVersion, 1)), read(t, filepath.Join(output, artifact.Filename)), 0755)
	}
	o.binaries = prepared
	if err := build(o); err == nil {
		t.Fatal("Accepted prepared binaries with another version")
	}
	if _, err := os.Stat(o.output); !os.IsNotExist(err) {
		t.Fatal("Failed release published output")
	}
	leaked, _ := filepath.Glob(filepath.Join(filepath.Dir(o.output), ".matvenus-release-*"))
	if len(leaked) != 0 {
		t.Fatalf("Failed release staging leaked: %v", leaked)
	}
	// Renaming a binary from another architecture also fails before publication.
	put(t, filepath.Join(output, "matvenus-"+firstVersion+"-linux-amd64"), read(t, filepath.Join(output, "matvenus-"+firstVersion+"-linux-arm64")), 0755)
	o.version, o.binaries, o.output = firstVersion, output, filepath.Join(t.TempDir(), "wrong-target")
	if err := build(o); err == nil {
		t.Fatal("Accepted prepared binaries from another architecture")
	}
}

func TestReleaseSigningKeyRejectsUnsafeFiles(t *testing.T) {
	_, path := testKey(t)
	if _, err := readSigningKey(path); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readSigningKey(path); err == nil {
			t.Fatal("Accepted broadly readable signing key")
		}
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(t.TempDir(), "key-link")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if _, err := readSigningKey(link); err == nil {
			t.Fatal("Accepted a signing key symlink")
		}
	}
	put(t, path, []byte("invalid PEM"), 0600)
	if _, err := readSigningKey(path); err == nil {
		t.Fatal("Accepted invalid PEM")
	}
}
