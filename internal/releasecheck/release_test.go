package releasecheck

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func uniqueMarker(t *testing.T) string {
	t.Helper()
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	return "releasecheck-" + hex.EncodeToString(buf[:])
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	skip := map[string]bool{".git": true, "dist": true, "bin": true, "out": true, "tmp": true, "data": true, "graphify-out": true}
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if skip[info.Name()] || strings.HasPrefix(info.Name(), "data_test_backup_") || strings.HasSuffix(info.Name(), ".exe") {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func goBuild(t *testing.T, dir, out, pkg string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, pkg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, output)
	}
}

func TestReleaseArtifactExcludesPrivateData(t *testing.T) {
	root := repoRoot(t)
	work := t.TempDir()
	src := filepath.Join(work, "src")
	copyTree(t, root, src)
	marker := uniqueMarker(t)
	if err := os.WriteFile(filepath.Join(src, ".env"), []byte("BOT_TOKEN=123456:"+marker+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(work, "out", "bot")
	goBuild(t, src, artifact, "./cmd/bot")
	markers := map[string][]byte{
		"private-marker":     []byte(marker),
		"build-dir-abs-path": []byte(src),
	}
	found := ScanFile(artifact, markers)
	for name := range markers {
		outcome := "absent"
		for _, f := range found {
			if f == name {
				outcome = "LEAKED"
			}
		}
		t.Logf("%s: %s", name, outcome)
	}
	if len(found) > 0 {
		t.Fatalf("release artifact contains private data: %v", found)
	}
}

func TestScanDetectsMarkerInCorruptedSample(t *testing.T) {
	marker := uniqueMarker(t)
	fake := filepath.Join(t.TempDir(), "fake-artifact")
	payload := []byte{0x7f, 'E', 'L', 'F', 0x02, 0x01, 0x01}
	payload = append(payload, marker...)
	if err := os.WriteFile(fake, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	found := ScanFile(fake, map[string][]byte{"private-marker": []byte(marker)})
	if len(found) != 1 || found[0] != "private-marker" {
		t.Fatalf("scanner missed corrupted sample: %v", found)
	}
	t.Logf("corrupted-sample: detected")
}

func TestDockerContextExcludesLocalData(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".dockerignore"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	have := map[string]bool{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "!") {
			have[line] = true
		}
	}
	required := []string{
		".env", ".env.*", "*.local.env", "data/", "*.session", "*.vault", "*.bin",
		"accounts.yaml", "ai-homes/", "auth.json", "bin/", "dist/", "build/", "tmp/",
		"out/", "*.log", "*.prof", "*.pprof", ".git",
	}
	missing := 0
	for _, pattern := range required {
		if !have[pattern] {
			missing++
			t.Logf("dockerignore %s: MISSING", pattern)
		}
	}
	if missing > 0 {
		t.Fatalf("dockerignore missing %d required patterns", missing)
	}
	t.Logf("dockerignore-local-data: excluded")
}

func TestDockerfileKeepsReleaseProfile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	required := []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64", "GOWORK=off", "-trimpath", `-ldflags="-s -w"`}
	missing := 0
	for _, token := range required {
		if !strings.Contains(text, token) {
			missing++
			t.Logf("dockerfile %s: MISSING", token)
		}
	}
	if missing > 0 {
		t.Fatalf("dockerfile missing %d release-profile tokens", missing)
	}
	t.Logf("dockerfile-release-profile: present")
}
