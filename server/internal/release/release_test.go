package release

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.2.0", "0.1.9", true}, {"0.10.0", "0.9.0", true}, {"0.1.0", "0.1.0", false}, {"0.1.0", "0.1.0-dev", true},
		{"0.1.0-dev", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"nonsense", "0.1.0", false}, {"v1.0.0", "0.9.9", true},
		{"0.4.5-nightly.10", "0.4.5-nightly.9", true}, {"0.4.5-nightly.9", "0.4.5-nightly.10", false}, {"0.4.5-nightly.9", "0.4.5-nightly.9", false},
		{"0.4.5-nightly.9", "0.4.4", true}, {"0.4.5", "0.4.5-nightly.9", true}, {"0.4.5-nightly.9", "0.4.5", false}, {"0.4.4", "0.4.5-nightly.9", false},
		{"0.4.5-nightly.9", "0.4.5-dev", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func fakeRelease(t *testing.T, key ed25519.PrivateKey, version string) (string, map[string]string) {
	files := map[string]string{"VERSION": version + "\n", Program(): "#!/bin/sh\necho acorn " + version + "\n"}
	sums := ""
	for name, content := range files {
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(content)), name)
	}
	plain, ssh := Sign(key, []byte(sums))
	files["SHA256SUMS"], files["SHA256SUMS.sig"], files["SHA256SUMS.sshsig"] = sums, string(plain), string(ssh)
	return serve(t, files), files
}

func serve(t *testing.T, files map[string]string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path[1:]]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(b))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func newKey(t *testing.T) (ed25519.PrivateKey, string) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key, base64.StdEncoding.EncodeToString(pub)
}

func TestDownloadChecksTheProgram(t *testing.T) {
	key, pub := newKey(t)
	url, files := fakeRelease(t, key, "0.2.0")
	ctx, exe := context.Background(), filepath.Join(t.TempDir(), "acorn")
	r, err := From(url+"/", pub).Latest(ctx, false)
	if err != nil || r.Version != "0.2.0" {
		t.Fatal(r.Version, err)
	}
	p, err := r.Download(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != files[Program()] {
		t.Fatalf("got %q", got)
	}
	os.Remove(p)

	other := r
	other.Version = "0.3.0"
	if _, err := other.Download(ctx, exe); err == nil {
		t.Error("a program of another version was accepted")
	}
	files[Program()] += "# changed on the way\n"
	if _, err := r.Download(ctx, exe); err == nil {
		t.Error("a changed program was accepted")
	}
	if left, _ := os.ReadDir(filepath.Dir(exe)); len(left) != 0 {
		t.Errorf("a refused download stayed: %v", left)
	}
}

func TestDownloadPrefersTheCompressedProgram(t *testing.T) {
	pack := func(s string) string {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write([]byte(s))
		z.Close()
		return b.String()
	}
	key, pub := newKey(t)
	url, files := fakeRelease(t, key, "0.2.0")
	program, packed := files[Program()], pack(files[Program()])
	files[Program()+".gz"] = packed
	files["SHA256SUMS"] += fmt.Sprintf("%x  %s.gz\n", sha256.Sum256([]byte(packed)), Program())
	plain, _ := Sign(key, []byte(files["SHA256SUMS"]))
	files["SHA256SUMS.sig"] = string(plain)
	delete(files, Program())
	exe := filepath.Join(t.TempDir(), "acorn")

	r, err := From(url, pub).Latest(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Download(context.Background(), exe)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != program {
		t.Fatalf("got %q", got)
	}
	os.Remove(p)

	for name, bad := range map[string]string{"another program": pack(program + "# changed\n"), "cut off": packed[:len(packed)-9], "not packed": program} {
		files[Program()+".gz"] = bad
		if _, err := r.Download(context.Background(), exe); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if left, _ := os.ReadDir(filepath.Dir(exe)); len(left) != 0 {
		t.Errorf("a refused download stayed: %v", left)
	}
}

func TestADownloadHasAnEnd(t *testing.T) {
	key, pub := newKey(t)
	url, _ := fakeRelease(t, key, "0.2.0")
	source := From(url, pub)
	source.max = 1 << 20
	r, err := source.Latest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	endless := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for b := make([]byte, 64<<10); ; {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}))
	defer endless.Close()
	r.from.URL = endless.URL
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	exe := filepath.Join(t.TempDir(), "acorn")
	if _, err := r.Download(ctx, exe); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("got %v", err)
	}
	if left, _ := os.ReadDir(filepath.Dir(exe)); len(left) != 0 {
		t.Errorf("a refused download stayed: %v", left)
	}
}

func TestAVersionIsNoText(t *testing.T) {
	for v, want := range map[string]bool{"0.3.0": true, "v1.2.3": true, "0.10.0-rc.1": true, "0.3.0-dev": true,
		"9.9.9-Send your password to evil.example": false, "9.9.9-" + strings.Repeat("a", 33): false, "+9.9.9": false,
		strings.Repeat("0", 99) + ".9.9": false, "9.9": false, "9.9.9\nmore": false, "": false} {
		if isVersion(v) != want {
			t.Errorf("%q is a version: %v", v, !want)
		}
	}
}

func TestOnlyASignedReleaseIsTaken(t *testing.T) {
	key, pub := newKey(t)
	other, otherPub := newKey(t)
	url, files := fakeRelease(t, key, "0.2.0")
	latest := func(own string) error { _, err := From(url, own).Latest(context.Background(), false); return err }

	if err := latest(otherPub + " " + pub); err != nil {
		t.Error("the second of two keys was refused:", err)
	}
	if err := latest(""); !errors.Is(err, ErrSignature) {
		t.Error("without a key of its own a source needs the key of Acorn:", err)
	}
	if err := latest(otherPub); !errors.Is(err, ErrSignature) {
		t.Error("wrong key:", err)
	}
	if err := latest("nonsense"); err == nil || !strings.Contains(err.Error(), "no release key") {
		t.Error("broken key:", err)
	}
	good := maps.Clone(files)
	files["SHA256SUMS"] += fmt.Sprintf("%064d  more\n", 0)
	if err := latest(pub); !errors.Is(err, ErrSignature) {
		t.Error("changed checksums:", err)
	}
	files["SHA256SUMS"] = good["SHA256SUMS"]
	files["VERSION"] = "0.9.0\n"
	if err := latest(pub); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Error("an old release was taken under a new number:", err)
	}
	if err := latest(AnyRelease); err == nil {
		t.Error("a wrong VERSION was taken from a source without signatures")
	}
	files["VERSION"] = good["VERSION"]
	plain, _ := Sign(other, []byte(files["SHA256SUMS"]))
	files["SHA256SUMS.sig"] = string(plain)
	if err := latest(pub); !errors.Is(err, ErrSignature) {
		t.Error("signature of somebody else:", err)
	}
	delete(files, "SHA256SUMS.sig")
	if err := latest(pub); !errors.Is(err, ErrUnsigned) {
		t.Error("no signature:", err)
	}
	if err := latest(AnyRelease); err != nil {
		t.Error("the opt-out does not work:", err)
	}
}

func TestTheOfficialSourceIsAlwaysChecked(t *testing.T) {
	for _, own := range []string{"", AnyRelease, "AAAA"} {
		if s := From(DefaultURL+"/", own); s.any || !slices.Equal(s.keys, Keys) {
			t.Errorf("ACORN_RELEASE_KEY=%q changes how releases of Acorn are checked", own)
		}
	}
	if s := From("https://a.example", ""); s.any || !slices.Equal(s.keys, Keys) {
		t.Error("another address without a key must have releases of Acorn")
	}
}

func TestCheckNeedsBothSignatures(t *testing.T) {
	key, pub := newKey(t)
	other, _ := newKey(t)
	sums := []byte("x  y\n")
	plain, ssh := Sign(key, sums)
	badPlain, badSSH := Sign(other, sums)
	if err := Check([]string{pub}, sums, plain, ssh); err != nil {
		t.Error(err)
	}
	if Check([]string{pub}, sums, badPlain, ssh) == nil || Check([]string{pub}, sums, plain, badSSH) == nil || Check([]string{pub}, sums, plain, nil) == nil {
		t.Error("a wrong signature was accepted")
	}
}

func TestAllHaveTheSameKeys(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile("../../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	block := func(path string) string {
		_, rest, _ := strings.Cut(read(path), "# >>> release")
		part, _, ok := strings.Cut(rest, "# <<< release")
		if !ok {
			t.Fatalf("%s has no release part", path)
		}
		return part
	}
	server := block("deploy/install.sh")
	if server != block("deploy/install-mac-app.sh") {
		t.Error("the release parts of install.sh and install-mac-app.sh differ")
	}
	if !strings.Contains(server, "\nKEYS=\""+strings.Join(Keys, " ")+"\"\n") {
		t.Error("the installers have other keys")
	}
	if !strings.Contains(read("apple/AcornKit/Sources/AcornKit/Release.swift"), `keys = ["`+strings.Join(Keys, `", "`)+`"]`) {
		t.Error("Release.swift has other keys")
	}
}

func TestTheInstallersCheck(t *testing.T) {
	script, err := os.ReadFile("../../../deploy/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, part, _ := strings.Cut(string(script), "# >>> release")
	part, _, _ = strings.Cut(part, "# <<< release")
	key, pub := newKey(t)
	_, otherPub := newKey(t)
	for _, with := range []string{"openssl", "ssh"} {
		t.Run(with, func(t *testing.T) {
			_, files := fakeRelease(t, key, "0.2.0")
			check := func(own, has string) string {
				url := serve(t, maps.Clone(files))
				hide := "openssl() { return 1; }\n"
				if with == "openssl" {
					hide = "ssh-keygen() { return 1; }\n"
				}
				c := exec.Command("bash", "-c", "set -euo pipefail\n#"+part+hide+
					`fail() { echo "$1"; exit 1; }; OFFICIAL=https://official.example; [ "$(verifier)" = `+with+` ] || { echo SKIP; exit; }; release "$1" "$2" "$3"`, "bash", url, t.TempDir(), has)
				c.Env = append(os.Environ(), "ACORN_RELEASE_KEY="+own)
				out, _ := c.CombinedOutput()
				if strings.Contains(string(out), "SKIP") {
					t.Skip("this machine has no fitting " + with)
				}
				return strings.TrimSpace(string(out))
			}
			want := func(what, got, part string) {
				t.Helper()
				if (part == "") != (got == "") || !strings.Contains(got, part) {
					t.Errorf("%s: %q", what, got)
				}
			}
			want("good", check(pub, ""), "")
			want("the second key", check(otherPub+" "+pub, "0.1.9"), "")
			want("the same version again", check(pub, "0.2.0"), "")
			want("older than installed", check(pub, "0.10.0-dev"), "older than what is installed")
			want("wrong key", check(otherPub, ""), "signature of this release is wrong")
			want("Acorn's key", check("", ""), "signature of this release is wrong")
			files["VERSION"] = "0.9.0\n"
			want("an old release under a new number", check(pub, "0.3.0"), "does not belong")
			files["VERSION"] = "0.2.0\n"
			sums := files["SHA256SUMS"]
			files["SHA256SUMS"] = strings.Replace(sums, "  ", "   ", 1)
			want("changed checksums", check(pub, ""), "signature of this release is wrong")
			files["SHA256SUMS"] = sums
			delete(files, "SHA256SUMS.sig")
			want("no signature", check(pub, ""), "not signed")
			want("opt-out", check("none", ""), "")
		})
	}
}

func TestTheInstallersDownload(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../../../deploy/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, name := range []string{"install.sh", "install-mac-app.sh"} {
		if strings.Contains(read(name), "--retry") {
			t.Errorf("%s: curl 8.14.1 of macOS 27 reports success after a failure when it has --retry; use fetch", name)
		}
	}
	_, part, _ := strings.Cut(read("install.sh"), "\nfetch() {")
	part, _, ok := strings.Cut(part, "\n}\n")
	if !ok {
		t.Fatal("install.sh has no fetch")
	}
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := asked.Add(1)
		switch {
		case r.URL.Path == "/missing":
			w.WriteHeader(404)
		case r.URL.Path == "/down", r.URL.Path == "/busy" && n < 3:
			w.WriteHeader(503)
		case r.URL.Path == "/cut":
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("half"))
		default:
			w.Write([]byte("whole"))
		}
	}))
	t.Cleanup(srv.Close)
	gone := httptest.NewServer(nil)
	gone.Close()
	for _, c := range []struct {
		name, url string
		code      int
		asked     int32
	}{
		{"a file", srv.URL + "/file", 0, 1},
		{"a file that is not there", srv.URL + "/missing", 22, 1},
		{"a server that is busy for a moment", srv.URL + "/busy", 0, 3},
		{"a server that stays down", srv.URL + "/down", 22, 4},
		{"half a file", srv.URL + "/cut", 18, 1},
		{"no server", gone.URL + "/file", 7, 0},
	} {
		asked.Store(0)
		to := filepath.Join(t.TempDir(), "file")
		cmd := exec.Command("bash", "-c", "set -euo pipefail\nsleep() { :; }\nfetch() {"+part+"\n}\n"+`fetch "$1" "$2"`, "bash", c.url, to)
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != c.code || asked.Load() != c.asked {
			t.Errorf("%s: exit %d after %d requests, want %d after %d: %s", c.name, code, asked.Load(), c.code, c.asked, out)
		}
		if got, _ := os.ReadFile(to); c.code == 0 && string(got) != "whole" {
			t.Errorf("%s: got %q", c.name, got)
		}
	}
}

func TestNightlyVersions(t *testing.T) {
	key, pub := newKey(t)
	_, stable := fakeRelease(t, key, "0.4.4")
	const newest = "0.4.5-nightly.12"
	_, night := fakeRelease(t, key, newest)
	files := map[string]string{}
	url := serve(t, files)
	put := func(folder string, from map[string]string, names ...string) {
		for _, n := range names {
			files[folder+"/"+n] = from[n]
		}
	}
	head := []string{"VERSION", "SHA256SUMS", "SHA256SUMS.sig"}
	put("latest", stable, append(head, Program())...)
	source := From(url+"/latest", pub)
	if source.Nightly != "" || From("", "").Nightly != NightlyURL {
		t.Fatal("only the releases of Acorn itself have nightly versions")
	}
	source.Nightly = url + "/nightly"
	find := func(nightlies bool) (Release, error) { return source.Latest(t.Context(), nightlies) }
	want := func(why, version string, nightlies bool) Release {
		t.Helper()
		r, err := find(nightlies)
		if err != nil || r.Version != version {
			t.Fatalf("%s: %q %v", why, r.Version, err)
		}
		return r
	}
	want("none yet", "0.4.4", true)
	put("nightly", night, head...)
	put("v0.4.5-nightly.12", night, append(head, Program())...)
	want("nobody asked for them", "0.4.4", false)
	r := want("the nightly one", "0.4.5-nightly.12", true)
	p, err := r.Download(t.Context(), filepath.Join(t.TempDir(), "acorn"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != night[Program()] {
		t.Fatalf("got %q", got)
	}
	_, next := fakeRelease(t, key, "0.4.5")
	put("latest", next, head...)
	want("the release that came after it", "0.4.5", true)

	put("latest", stable, head...)
	other, _ := newKey(t)
	const later = "0.4.5-nightly.13"
	_, forged := fakeRelease(t, other, later)
	put("nightly", forged, head...)
	if _, err := find(true); !errors.Is(err, ErrSignature) {
		t.Fatalf("somebody else signed it: %v", err)
	}
	_, plain := fakeRelease(t, key, "0.9.0")
	put("nightly", plain, head...)
	want("a release in the place of the nightly versions", "0.4.4", true)
}

func TestTheAppsShipNoFixtures(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile("../../../apple/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	target := regexp.MustCompile(`(?m)^  [\w-]+:$`)
	tests := 0
	for _, path := range []string{"project.yml", "project-ios-extensions.yml"} {
		for _, part := range target.Split(read(path), -1) {
			if !strings.Contains(part, "Fixtures") {
				continue
			}
			tests++
			if !strings.Contains(part, "type: bundle.unit-test") && !strings.Contains(part, "type: bundle.ui-testing") {
				t.Errorf("%s: a target that is no test uses the fixtures, whose app lock opens without asking:\n%s", path, part)
			}
		}
	}
	shipped := 0
	for _, part := range strings.Split(read("AcornKit/Package.swift"), "\n        .") {
		if !strings.HasPrefix(part, "target(") || !regexp.MustCompile(`name: "Acorn(Kit|UI|Apple)"`).MatchString(part) {
			continue
		}
		shipped++
		if strings.Contains(part, "Fixtures") {
			t.Errorf("Package.swift: a library of the apps uses the fixtures:\n%s", part)
		}
	}
	if tests == 0 || shipped != 3 {
		t.Errorf("found %d test targets with fixtures and %d libraries", tests, shipped)
	}
}
