package sshtransport

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func fixtureTransport(t *testing.T) *Transport {
	t.Helper()
	root := t.TempDir()
	// These synthetic user and system configs must pass OpenSSH's normal
	// permissions checks even when the host's TEMP directory is shared.
	if err := localstate.ProtectDirectory(root); err != nil {
		t.Fatal(err)
	}
	v := New(filepath.Join(root, "Bot Data", "SSH"))
	v.home = filepath.Join(root, "home")
	v.system = filepath.Join(root, "system", "ssh_config")
	for _, p := range []string{v.root, filepath.Join(v.home, ".ssh"), filepath.Dir(v.system)} {
		if e := os.MkdirAll(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	t.Cleanup(v.Close)
	return v
}
func put(t *testing.T, path, text string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func TestConfigurationIndexIsInertAndKeepsExistingFiles(t *testing.T) {
	v := fixtureTransport(t)
	marker := filepath.Join(v.root, "must-not-execute")
	put(t, v.path(), "Host private\n HostName 127.0.0.1\n")
	put(t, filepath.Join(v.home, ".ssh", "config"), "Include included\nMatch exec \"touch "+marker+"\"\n User unsafe\n")
	put(t, filepath.Join(v.home, ".ssh", "included"), "Host user user-two *.not-literal !excluded\n ProxyJump jump\n")
	put(t, v.system, "Include conf.d/*.conf\n")
	put(t, filepath.Join(filepath.Dir(v.system), "conf.d", "10.conf"), "Host system\n")
	a, e := v.Configuration()
	if e != nil {
		t.Fatal(e)
	}
	if strings.Join(a.Hosts, ",") != "private,system,user,user-two" {
		t.Fatal(a.Hosts)
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("preview executed Match exec")
	}
}

func TestSystemSSHResolvesPriorityAndRelativeSystemIncludes(t *testing.T) {
	v := fixtureTransport(t)
	put(t, v.path(), "Host target\n User bot-user\nHost *\n")
	put(t, filepath.Join(v.home, ".ssh", "config"), "Host target\n User ordinary-user\n HostName 127.0.0.2\n ProxyJump jump\nHost jump\n HostName 127.0.0.3\n")
	put(t, v.system, "Include conf.d/*.conf\n")
	put(t, filepath.Join(filepath.Dir(v.system), "conf.d", "1.conf"), "Include nested.conf\nHost target\n Port 2222\n")
	put(t, filepath.Join(filepath.Dir(v.system), "nested.conf"), "Host target\n ServerAliveInterval 37\n")
	dir := t.TempDir()
	p, e := v.compose(dir, false, "")
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), v.binary, "-G", "-F", p, "target")
	b, e := cmd.Output()
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"user bot-user\n", "hostname 127.0.0.2\n", "port 2222\n", "proxyjump jump\n", "serveraliveinterval 37\n", "clearallforwardings yes\n", "controlmaster false\n"} {
		if !strings.Contains(strings.ReplaceAll(string(b), "\r\n", "\n"), s) {
			t.Fatalf("missing %q in ssh -G", s)
		}
	}
}
func TestTargetRejectsShellOptionsAndKeepsBotPortSeparate(t *testing.T) {
	for _, bad := range []string{"-Fconfig", "x;touch", "user@host", "host/name", "x$(id)", "foo bar"} {
		if _, e := Address(api.SSHTarget{Host: bad}); e == nil {
			t.Fatal(bad)
		}
	}
	a, e := Address(api.SSHTarget{Host: "fedora", Port: 29317})
	if e != nil || a != "ssh://fedora:29317" {
		t.Fatal(a, e)
	}
	v, ok := Target(a)
	if !ok || v.Port != 29317 {
		t.Fatal(v)
	}
	x := New(t.TempDir())
	defer x.Close()
	if a, e = x.Resolve(context.Background(), "http://127.0.0.1:9317"); e != nil || a != "http://127.0.0.1:9317" {
		t.Fatal(a, e)
	}
}
func TestDynamicSystemIncludeFailsExplicitlyAtConnection(t *testing.T) {
	v := fixtureTransport(t)
	put(t, v.system, "Include ${HOME}/conditional\n")
	if _, e := v.compose(t.TempDir(), false, ""); e == nil || e.Error() != "ssh_system_include_dynamic" {
		t.Fatal(e)
	}
}
func TestInertIndexAndValidationNeverMirrorPrivateKeyFile(t *testing.T) {
	v := fixtureTransport(t)
	fake := filepath.Join(v.home, ".ssh", "fake_key")
	put(t, fake, "-----BEGIN OPENSSH PRIVATE KEY-----\nSENTINEL-FAKE-NOT-A-KEY\n-----END OPENSSH PRIVATE KEY-----\n")
	put(t, filepath.Join(v.home, ".ssh", "config"), "Include "+quote(fake)+"\n")
	a, e := v.Configuration()
	if e != nil {
		t.Fatal(e)
	}
	if a.Issue != "ssh_config_partial_index" {
		t.Fatal("key Include was not marked incomplete")
	}
	dir := t.TempDir()
	if _, e = v.compose(dir, true, "# draft\n"); e == nil {
		t.Fatal("key Include accepted")
	}
	files, _ := os.ReadDir(dir)
	for _, p := range files {
		b, _ := os.ReadFile(filepath.Join(dir, p.Name()))
		if strings.Contains(string(b), "SENTINEL-FAKE") {
			t.Fatal("private key mirrored")
		}
	}
}
