// Command release builds signed, fixed-version CLI packages for installer use.
package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"debug/buildinfo"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

//go:embed assets/install.sh assets/install.ps1
var templates embed.FS

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)
var targets = []struct{ os, arch string }{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}, {"windows", "amd64"}}

type options struct{ version, source, output, key, binaries string }
type artifact struct {
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}
type provenance struct {
	SchemaVersion    int        `json:"schema_version"`
	Name             string     `json:"name"`
	Version          string     `json:"version"`
	GoVersion        string     `json:"go_version"`
	GitCommit        string     `json:"packaging_git_commit"`
	SourceDirty      bool       `json:"source_dirty"`
	BinarySource     string     `json:"binary_source"`
	SigningKeySHA256 string     `json:"signing_key_sha256"`
	Artifacts        []artifact `json:"artifacts"`
	NativeRuntime    string     `json:"native_runtime"`
	PlatformSigning  string     `json:"platform_signing"`
}

func main() {
	o := options{}
	npm := flag.Bool("npm-binaries", false, "Build only the executables for the npm package")
	flag.StringVar(&o.version, "version", "", "Required fixed release version")
	flag.StringVar(&o.source, "source", ".", "CLI module source directory")
	flag.StringVar(&o.output, "output", "", "New output directory (must not exist)")
	flag.StringVar(&o.key, "signing-key", "", "External RSA private PEM file; never copied to output")
	flag.StringVar(&o.binaries, "input-binaries", "", "Optional prepared/platform-signed binaries directory")
	flag.Parse()
	if flag.NArg() != 0 || !versionPattern.MatchString(o.version) || o.output == "" || (!*npm && o.key == "") || (*npm && (o.key != "" || o.binaries != "")) {
		fmt.Fprintln(os.Stderr, "Supply --version, --output and either --signing-key or --npm-binaries")
		os.Exit(2)
	}
	var err error
	if *npm {
		err = buildNPM(o)
	} else {
		err = build(o)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Release build failed:", err)
		os.Exit(1)
	}
	fmt.Println(o.output)
}
func readSigningKey(path string) (*rsa.PrivateKey, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return nil, errors.New("Invalid external signing key file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("Signing key must be readable only by its owner")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("Cannot read signing key")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(data) > 16384 {
		return nil, errors.New("Cannot read signing key")
	}
	block, rest := pem.Decode(data)
	if block == nil || len(strings.TrimSpace(string(rest))) != 0 {
		return nil, errors.New("Invalid signing PEM")
	}
	var key *rsa.PrivateKey
	if block.Type == "RSA PRIVATE KEY" {
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	} else {
		var parsed any
		parsed, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		key, _ = parsed.(*rsa.PrivateKey)
	}
	if err != nil || key == nil || key.N.BitLen() < 2048 || key.Validate() != nil {
		return nil, errors.New("RSA signing key must have at least 2048 bits")
	}
	return key, nil
}
func fileHash(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, err
}
func publicValues(key *rsa.PublicKey) (string, string, error) {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return "", "", err
	}
	p := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	e := []byte{}
	for value := key.E; value > 0; value >>= 8 {
		e = append([]byte{byte(value)}, e...)
	}
	xml := "<RSAKeyValue><Modulus>" + base64.StdEncoding.EncodeToString(key.N.Bytes()) + "</Modulus><Exponent>" + base64.StdEncoding.EncodeToString(e) + "</Exponent></RSAKeyValue>"
	return p, xml, nil
}
func command(source string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = source
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
func goExecutable() string {
	if path, err := exec.LookPath("go"); err == nil {
		return path
	}
	name := "go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(runtime.GOROOT(), "bin", name)
}
func verifyBinary(path, version, targetOS, targetArch, goVersion string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil || info.Path != "github.com/matwings/matvenus-cli/cmd/matvenus" || info.GoVersion != "go"+goVersion {
		return errors.New("Binary does not match the pinned CLI/toolchain")
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != targetOS || settings["GOARCH"] != targetArch || settings["CGO_ENABLED"] != "0" {
		return errors.New("Binary does not match its target")
	}
	// Go omits linker flags from build info with -trimpath. Probe the host binary;
	// every foreign binary must also pass the installer probe on its native OS.
	if targetOS == runtime.GOOS && targetArch == runtime.GOARCH {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, path, "--version").Output()
		if err != nil || strings.TrimSpace(string(out)) != "MatwingsVenus Open Platform CLI "+version {
			return errors.New("Binary does not report the requested fixed version")
		}
	}
	return nil
}
func moduleGoVersion(mod []byte) string {
	match := regexp.MustCompile(`(?m)^go ([0-9.]+)\r?$`).FindSubmatch(mod)
	if len(match) == 2 {
		return string(match[1])
	}
	return ""
}

func build(o options) error {
	if !versionPattern.MatchString(o.version) {
		return errors.New("Invalid release version")
	}
	key, err := readSigningKey(o.key)
	if err != nil {
		return err
	}
	source, required, goVersion, err := checkSource(o.source)
	if err != nil {
		return err
	}
	commit, err := command(source, "git", "rev-parse", "HEAD")
	if err != nil {
		return errors.New("Source commit unavailable")
	}
	dirty, err := command(source, "git", "status", "--porcelain", "--", ".")
	if err != nil {
		return err
	}
	output, err := filepath.Abs(o.output)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("Release output already exists or cannot be checked")
	}
	if err = os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".matvenus-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	public, xml, err := publicValues(&key.PublicKey)
	if err != nil {
		return err
	}
	publicHash := sha256.Sum256([]byte(public))
	meta := provenance{SchemaVersion: 1, Name: "MatwingsVenus Open Platform CLI", Version: o.version, GoVersion: goVersion, GitCommit: commit, SourceDirty: dirty != "", BinarySource: "checkout_build", SigningKeySHA256: hex.EncodeToString(publicHash[:]), NativeRuntime: "NOT_RUN", PlatformSigning: "NOT_RUN"}
	if o.binaries != "" {
		meta.BinarySource = "external_prepared"
	}
	for _, target := range targets {
		name := "matvenus-" + o.version + "-" + target.os + "-" + target.arch
		if target.os == "windows" {
			name += ".exe"
		}
		path := filepath.Join(stage, name)
		if o.binaries != "" {
			input := filepath.Join(o.binaries, name)
			info, err := os.Lstat(input)
			if err != nil || !info.Mode().IsRegular() {
				return errors.New("Missing prepared binary")
			}
			data, err := os.ReadFile(input)
			if err != nil {
				return err
			}
			if err = os.WriteFile(path, data, 0755); err != nil {
				return err
			}
		} else {
			if err := compile(source, path, o.version, target.os, target.arch); err != nil {
				return err
			}
		}
		if err = verifyBinary(path, o.version, target.os, target.arch, required); err != nil {
			return fmt.Errorf("Invalid %s/%s binary: %w", target.os, target.arch, err)
		}
		hash, size, err := fileHash(path)
		if err != nil {
			return err
		}
		meta.Artifacts = append(meta.Artifacts, artifact{target.os, target.arch, name, hash, size})
	}
	for _, name := range []string{"install.sh", "install.ps1"} {
		data, err := templates.ReadFile("assets/" + name)
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(strings.ReplaceAll(string(data), "@@PUBLIC_KEY_PEM@@", strings.TrimSpace(public)), "@@PUBLIC_KEY_XML@@", xml)
		if err = os.WriteFile(filepath.Join(stage, name), []byte(text), 0755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "release.json"), append(data, '\n'), 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "release-public-key.pem"), []byte(public), 0644); err != nil {
		return err
	}
	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES.txt"} {
		src := filepath.Join(source, name)
		info, err := os.Lstat(src)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("Missing regular release license file: " + name)
		}
		notice, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(stage, name), notice, 0644); err != nil {
			return err
		}
	}
	names := []string{"LICENSE", "THIRD_PARTY_NOTICES.txt", "install.sh", "install.ps1", "release.json"}
	for _, artifact := range meta.Artifacts {
		names = append(names, artifact.Filename)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, name := range names {
		hash, _, err := fileHash(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		sums.WriteString(hash + "  " + name + "\n")
	}
	checksum := []byte(sums.String())
	digest := sha256.Sum256(checksum)
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return errors.New("Manifest signing failed")
	}
	if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], signature) != nil {
		return errors.New("Generated signature did not verify")
	}
	if err = os.WriteFile(filepath.Join(stage, "SHA256SUMS"), checksum, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "SHA256SUMS.sig"), signature, 0644); err != nil {
		return err
	}
	if err = os.Chmod(stage, 0755); err != nil {
		return err
	}
	return os.Rename(stage, output)
}

func checkSource(dir string) (string, string, string, error) {
	source, err := filepath.Abs(dir)
	if err != nil {
		return "", "", "", err
	}
	goVersion, err := command(source, goExecutable(), "version")
	if err != nil {
		return "", "", "", errors.New("Pinned Go toolchain unavailable")
	}
	mod, err := os.ReadFile(filepath.Join(source, "go.mod"))
	if err != nil {
		return "", "", "", err
	}
	required := moduleGoVersion(mod)
	if required == "" || !strings.Contains(goVersion, "go"+required+" ") {
		return "", "", "", errors.New("Go version does not match go.mod")
	}
	return source, required, goVersion, nil
}

func compile(source, path, version, targetOS, targetArch string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	cmd := exec.CommandContext(ctx, goExecutable(), "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version="+version, "-o", path, "./cmd/matvenus")
	cmd.Dir = source
	cmd.Env = append(os.Environ(), "GOOS="+targetOS, "GOARCH="+targetArch, "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	cancel()
	if err != nil {
		return fmt.Errorf("Build failed for %s/%s", targetOS, targetArch)
	}
	return nil
}

// npm distributes executables as part of a single package, without the standalone installers.
func buildNPM(o options) error {
	source, required, _, err := checkSource(o.source)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(o.output)
	if err != nil {
		return err
	}
	if err = os.Mkdir(out, 0755); err != nil {
		return err
	}
	for _, target := range targets {
		dir := filepath.Join(out, target.os+"-"+target.arch)
		if err := os.Mkdir(dir, 0755); err != nil {
			return err
		}
		path := filepath.Join(dir, "matvenus")
		if target.os == "windows" {
			path += ".exe"
		}
		if err := compile(source, path, o.version, target.os, target.arch); err != nil {
			return err
		}
		if err := verifyBinary(path, o.version, target.os, target.arch, required); err != nil {
			return err
		}
	}
	return nil
}
