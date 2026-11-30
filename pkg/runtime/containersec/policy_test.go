package containersec

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dicode/dicode/pkg/task"
)

func TestValidate_NilConfig(t *testing.T) {
	if err := Validate(nil, Policy{}); err != nil {
		t.Fatalf("nil config must validate, got %v", err)
	}
}

// TestValidate_DefaultDeny pins the security floor: every dangerous config
// is rejected by the zero-value (default) policy.
func TestValidate_DefaultDeny(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *task.DockerConfig
		wantSub string // substring expected in the error
	}{
		{
			name:    "host network",
			cfg:     &task.DockerConfig{NetworkMode: "host"},
			wantSub: "network_mode",
		},
		{
			name:    "host network case-insensitive",
			cfg:     &task.DockerConfig{NetworkMode: "HOST"},
			wantSub: "network_mode",
		},
		{
			name:    "container network namespace",
			cfg:     &task.DockerConfig{NetworkMode: "container:abc"},
			wantSub: "network_mode",
		},
		{
			name:    "ns path network namespace",
			cfg:     &task.DockerConfig{NetworkMode: "ns:/proc/1/ns/net"},
			wantSub: "network_mode",
		},
		{
			name:    "cap_add SYS_ADMIN",
			cfg:     &task.DockerConfig{CapAdd: []string{"SYS_ADMIN"}},
			wantSub: "cap_add",
		},
		{
			name:    "cap_add CAP_ prefixed lowercase",
			cfg:     &task.DockerConfig{CapAdd: []string{"cap_sys_admin"}},
			wantSub: "cap_add",
		},
		{
			name:    "cap_add SYS_PTRACE",
			cfg:     &task.DockerConfig{CapAdd: []string{"SYS_PTRACE"}},
			wantSub: "cap_add",
		},
		{
			name:    "cap_add NET_ADMIN",
			cfg:     &task.DockerConfig{CapAdd: []string{"NET_ADMIN"}},
			wantSub: "cap_add",
		},
		{
			name:    "cap_add ALL",
			cfg:     &task.DockerConfig{CapAdd: []string{"ALL"}},
			wantSub: "cap_add",
		},
		{
			name:    "seccomp unconfined",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"seccomp=unconfined"}},
			wantSub: "security_opt",
		},
		{
			name:    "seccomp unconfined legacy colon separator",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"seccomp:unconfined"}},
			wantSub: "security_opt",
		},
		{
			name:    "seccomp unconfined with internal whitespace",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"seccomp = unconfined"}},
			wantSub: "security_opt",
		},
		{
			name:    "apparmor unconfined",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"apparmor=unconfined"}},
			wantSub: "security_opt",
		},
		{
			name:    "selinux label disable",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"label=disable"}},
			wantSub: "security_opt",
		},
		{
			name:    "systempaths unconfined",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"systempaths=unconfined"}},
			wantSub: "security_opt",
		},
		{
			name:    "podman unmask",
			cfg:     &task.DockerConfig{SecurityOpt: []string{"unmask=ALL"}},
			wantSub: "security_opt",
		},
		{
			name:    "bind mount host root",
			cfg:     &task.DockerConfig{Volumes: []string{"/:/host"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount docker socket",
			cfg:     &task.DockerConfig{Volumes: []string{"/var/run/docker.sock:/var/run/docker.sock"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount podman socket",
			cfg:     &task.DockerConfig{Volumes: []string{"/run/podman/podman.sock:/sock"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount rootless podman socket",
			cfg:     &task.DockerConfig{Volumes: []string{"/run/user/1000/podman/podman.sock:/sock"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount relocated docker socket by name",
			cfg:     &task.DockerConfig{Volumes: []string{"/srv/sockets/docker.sock:/sock"}},
			wantSub: "control socket",
		},
		{
			name:    "bind mount /proc",
			cfg:     &task.DockerConfig{Volumes: []string{"/proc:/host-proc"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount /sys",
			cfg:     &task.DockerConfig{Volumes: []string{"/sys:/host-sys"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount /etc",
			cfg:     &task.DockerConfig{Volumes: []string{"/etc:/host-etc:ro"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount under /etc",
			cfg:     &task.DockerConfig{Volumes: []string{"/etc/shadow:/x:ro"}},
			wantSub: "volumes",
		},
		{
			name:    "bind mount docker state dir",
			cfg:     &task.DockerConfig{Volumes: []string{"/var/lib/docker:/d"}},
			wantSub: "volumes",
		},
		{
			name:    "traversal escapes into /etc",
			cfg:     &task.DockerConfig{Volumes: []string{"/srv/data/../../etc:/x"}},
			wantSub: "volumes",
		},
		{
			name:    "traversal to host root",
			cfg:     &task.DockerConfig{Volumes: []string{"/srv/..:/x"}},
			wantSub: "volumes",
		},
		{
			name:    "relative bind mount source",
			cfg:     &task.DockerConfig{Volumes: []string{"../secrets:/x"}},
			wantSub: "relative",
		},
		{
			name: "multiple violations all reported",
			cfg: &task.DockerConfig{
				NetworkMode: "host",
				CapAdd:      []string{"SYS_ADMIN"},
				Volumes:     []string{"/:/host"},
			},
			wantSub: "network_mode",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.cfg, Policy{})
			if err == nil {
				t.Fatalf("expected rejection, got nil error")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not mention %q", err.Error(), tt.wantSub)
			}
		})
	}
}

// TestValidate_OperatorOptIn pins that each dangerous config passes when the
// operator explicitly allows it.
func TestValidate_OperatorOptIn(t *testing.T) {
	tests := []struct {
		name   string
		cfg    *task.DockerConfig
		policy Policy
	}{
		{
			name:   "host network allowed",
			cfg:    &task.DockerConfig{NetworkMode: "host"},
			policy: Policy{AllowHostNetwork: true},
		},
		{
			name:   "cap_add allowed by list",
			cfg:    &task.DockerConfig{CapAdd: []string{"SYS_PTRACE"}},
			policy: Policy{AllowedCapAdd: []string{"sys_ptrace"}},
		},
		{
			name:   "cap_add allowed with CAP_ prefix in policy",
			cfg:    &task.DockerConfig{CapAdd: []string{"NET_ADMIN"}},
			policy: Policy{AllowedCapAdd: []string{"CAP_NET_ADMIN"}},
		},
		{
			name:   "cap_add ALL allowed when policy allows ALL",
			cfg:    &task.DockerConfig{CapAdd: []string{"ALL", "SYS_ADMIN"}},
			policy: Policy{AllowedCapAdd: []string{"ALL"}},
		},
		{
			name:   "insecure security_opt allowed",
			cfg:    &task.DockerConfig{SecurityOpt: []string{"seccomp=unconfined"}},
			policy: Policy{AllowInsecureSecurityOpt: true},
		},
		{
			name:   "bind mount inside allowed root",
			cfg:    &task.DockerConfig{Volumes: []string{"/srv/shared/data:/data"}},
			policy: Policy{AllowedVolumeRoots: []string{"/srv/shared"}},
		},
		{
			name:   "allowed root overrides built-in denylist",
			cfg:    &task.DockerConfig{Volumes: []string{"/etc/myapp:/cfg:ro"}},
			policy: Policy{AllowedVolumeRoots: []string{"/etc/myapp"}},
		},
		{
			name:   "allowed root slash allows everything",
			cfg:    &task.DockerConfig{Volumes: []string{"/var/lib/docker:/d"}},
			policy: Policy{AllowedVolumeRoots: []string{"/"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Validate(tt.cfg, tt.policy); err != nil {
				t.Errorf("expected pass with opt-in, got %v", err)
			}
		})
	}
}

// TestValidate_PartialOptInStillDeniesOthers ensures opting in to one escape
// does not loosen the rest of the floor.
func TestValidate_PartialOptInStillDeniesOthers(t *testing.T) {
	cfg := &task.DockerConfig{
		NetworkMode: "host",
		CapAdd:      []string{"SYS_ADMIN"},
	}
	err := Validate(cfg, Policy{AllowHostNetwork: true})
	if err == nil {
		t.Fatalf("cap_add SYS_ADMIN must still be rejected when only host network is allowed")
	}
	if strings.Contains(err.Error(), "network_mode") {
		t.Errorf("allowed host network must not appear as a violation: %v", err)
	}
	if !strings.Contains(err.Error(), "cap_add") {
		t.Errorf("expected cap_add violation in %v", err)
	}
}

// TestValidate_SafeConfigsPass pins that ordinary configs are untouched by
// the floor.
func TestValidate_SafeConfigsPass(t *testing.T) {
	tests := []struct {
		name string
		cfg  *task.DockerConfig
	}{
		{name: "empty config", cfg: &task.DockerConfig{Image: "alpine"}},
		{name: "bridge network", cfg: &task.DockerConfig{NetworkMode: "bridge"}},
		{name: "none network", cfg: &task.DockerConfig{NetworkMode: "none"}},
		{name: "custom network", cfg: &task.DockerConfig{NetworkMode: "my-net"}},
		{name: "benign cap_add", cfg: &task.DockerConfig{CapAdd: []string{"NET_BIND_SERVICE", "CHOWN"}}},
		{name: "cap_drop ALL", cfg: &task.DockerConfig{CapDrop: []string{"ALL"}}},
		{name: "hardening security_opt", cfg: &task.DockerConfig{SecurityOpt: []string{"no-new-privileges:true"}}},
		{name: "named volume", cfg: &task.DockerConfig{Volumes: []string{"mydata:/data"}}},
		{name: "named volume with opts", cfg: &task.DockerConfig{Volumes: []string{"my_vol.2:/data:ro"}}},
		{name: "anonymous volume", cfg: &task.DockerConfig{Volumes: []string{"/data"}}},
		{name: "benign bind mount", cfg: &task.DockerConfig{Volumes: []string{"/srv/app-data:/data:ro"}}},
		{name: "read only and user", cfg: &task.DockerConfig{ReadOnly: true, User: "65532:65532"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Validate(tt.cfg, Policy{}); err != nil {
				t.Errorf("safe config rejected: %v", err)
			}
		})
	}
}

// TestValidate_SymlinkEscape ensures a symlink inside an allowed root that
// points at a sensitive path is resolved before the allow-root check.
func TestValidate_SymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows temp dir is a drive path; a symlink there to /etc does not name the engine's /etc")
	}
	root := t.TempDir()
	link := filepath.Join(root, "etc-link")
	if err := os.Symlink("/etc", link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}

	cfg := &task.DockerConfig{Volumes: []string{link + ":/x"}}

	// Allowlist mode: the symlink resolves to /etc, outside the allowed root.
	err := Validate(cfg, Policy{AllowedVolumeRoots: []string{root}})
	if err == nil {
		t.Fatalf("symlink escaping the allowed root must be rejected")
	}

	// Denylist mode: the symlink resolves to /etc, which is sensitive.
	err = Validate(cfg, Policy{})
	if err == nil {
		t.Fatalf("symlink pointing at /etc must be rejected by the default denylist")
	}
}

// TestValidate_TraversalOutsideAllowedRoot covers ".." escapes when
// allowed_volume_roots is configured.
func TestValidate_TraversalOutsideAllowedRoot(t *testing.T) {
	cfg := &task.DockerConfig{Volumes: []string{"/srv/shared/../../etc/shadow:/x"}}
	err := Validate(cfg, Policy{AllowedVolumeRoots: []string{"/srv/shared"}})
	if err == nil {
		t.Fatalf("traversal escaping the allowed root must be rejected")
	}

	// A sibling directory that merely shares the root as a string prefix
	// must not pass ("/srv/shared-evil" is not within "/srv/shared").
	cfg = &task.DockerConfig{Volumes: []string{"/srv/shared-evil/data:/x"}}
	if err := Validate(cfg, Policy{AllowedVolumeRoots: []string{"/srv/shared"}}); err == nil {
		t.Fatalf("string-prefix sibling of an allowed root must be rejected")
	}
}

func TestNormalizeCap(t *testing.T) {
	tests := []struct{ in, want string }{
		{"SYS_ADMIN", "SYS_ADMIN"},
		{"sys_admin", "SYS_ADMIN"},
		{"CAP_SYS_ADMIN", "SYS_ADMIN"},
		{"cap_net_admin", "NET_ADMIN"},
		{" all ", "ALL"},
	}
	for _, tt := range tests {
		if got := NormalizeCap(tt.in); got != tt.want {
			t.Errorf("NormalizeCap(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// withHostOS forces the daemon OS seen by the policy for one test. A forced
// OS other than the test's own has no filesystem here, so nothing resolves.
func withHostOS(t *testing.T, goos string) {
	t.Helper()
	prev := hostOS
	hostOS = goos
	t.Cleanup(func() { hostOS = prev })
	if goos != runtime.GOOS {
		withResolver(t, func(string) (string, error) { return "", fs.ErrNotExist })
		prevL, prevS := lstat, stat
		lstat = func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
		stat = lstat
		t.Cleanup(func() { lstat, stat = prevL, prevS })
	}
}

// withResolver replaces the symlink resolver for one test.
func withResolver(t *testing.T, fn func(string) (string, error)) {
	t.Helper()
	prev := resolveExisting
	resolveExisting = fn
	t.Cleanup(func() { resolveExisting = prev })
}

// prefixResolver fakes symlinked directories: each key prefix of a
// slash-form path resolves to its value.
func prefixResolver(links map[string]string) func(string) (string, error) {
	return func(p string) (string, error) {
		p = filepath.ToSlash(p)
		for from, to := range links {
			if p == from || strings.HasPrefix(p, from+"/") {
				return to + strings.TrimPrefix(p, from), nil
			}
		}
		return p, nil
	}
}

// TestValidate_WindowsHostPOSIXSources pins that POSIX sources are judged
// in the engine's namespace on a Windows daemon.
func TestValidate_WindowsHostPOSIXSources(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{
		"/:/host",
		"/etc:/x",
		"/proc:/p",
		"/var/lib/docker:/d",
		"/srv/../etc:/x",
		"/var/run/docker.sock:/s",
		"/srv/sockets/podman.sock:/s",
	} {
		t.Run(v, func(t *testing.T) {
			err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
			if err == nil || !strings.Contains(err.Error(), "volumes") {
				t.Fatalf("expected volume rejection, got %v", err)
			}
		})
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/app-data:/data"}}, Policy{}); err != nil {
		t.Errorf("benign POSIX bind mount rejected on windows host: %v", err)
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/shared/data:/d"}}, Policy{AllowedVolumeRoots: []string{"/srv/shared"}}); err != nil {
		t.Errorf("POSIX source inside POSIX root rejected on windows host: %v", err)
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/shared/../../etc:/d"}}, Policy{AllowedVolumeRoots: []string{"/srv/shared"}}); err == nil {
		t.Errorf("POSIX traversal out of the allowed root admitted on windows host")
	}
}

// TestValidate_DriveLetterSourceDeniedByDefault pins that a drive-letter
// source is a host path, never a named volume, on every daemon OS.
func TestValidate_DriveLetterSourceDeniedByDefault(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			for _, v := range []string{
				`C:\Users\x:/data`,
				"C:/Users/x:/data:ro",
				`c:\Windows:/w`,
				`D:\`,
			} {
				err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
				if err == nil {
					t.Fatalf("%q: drive-letter source must be denied by default", v)
				}
				if !strings.Contains(err.Error(), "Windows drive path") {
					t.Errorf("%q: error %q does not explain the drive-path denial", v, err)
				}
			}
		})
	}
}

func TestValidate_DriveLetterAllowlist(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			driveRoot := Policy{AllowedVolumeRoots: []string{`C:\srv`}}
			for _, v := range []string{`C:\srv\data:/d`, "c:/SRV/data:/d", `C:\srv:/d:ro`} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, driveRoot); err != nil {
					t.Errorf("%q inside drive root rejected: %v", v, err)
				}
			}
			for _, v := range []string{`C:\srv\..\Windows:/w`, `C:\srv-evil:/x`, `D:\srv:/x`, "/srv:/x"} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, driveRoot); err == nil {
					t.Errorf("%q must be rejected under drive root C:\\srv", v)
				}
			}
			posixRoot := Policy{AllowedVolumeRoots: []string{"/srv"}}
			if err := Validate(&task.DockerConfig{Volumes: []string{`C:\srv:/x`}}, posixRoot); err == nil {
				t.Errorf("POSIX root /srv must not admit drive source C:\\srv")
			}
			if err := Validate(&task.DockerConfig{Volumes: []string{`C:\srv\data:/d`}}, Policy{AllowedVolumeRoots: []string{`C:\`}}); err != nil {
				t.Errorf("drive root C:\\ must admit C:\\srv\\data: %v", err)
			}
		})
	}
}

func TestIsAbsVolumeRoot(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"/", true},
		{"/srv/x", true},
		{`C:\srv`, true},
		{"C:/srv", true},
		{`c:\`, true},
		{"srv/x", false},
		{"./x", false},
		{"../x", false},
		{"C:", false},
		{"C:srv", false},
		{`\srv`, false},
		{"//server/share", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := IsAbsVolumeRoot(tt.in); got != tt.want {
			t.Errorf("IsAbsVolumeRoot(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

// TestValidate_WindowsHostDriveAliases pins that the engines' POSIX
// spellings of a host drive are judged as drive paths on a Windows daemon.
func TestValidate_WindowsHostDriveAliases(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{
		"/c/Windows:/w",
		"//c/Windows:/w",
		"/mnt/c/Users:/u",
		"/mnt/host/c:/x",
		"/host_mnt/c/x:/x",
		"/C:/x",
	} {
		t.Run(v, func(t *testing.T) {
			err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
			if err == nil {
				t.Fatalf("drive alias must be denied by default")
			}
			src, _, _ := strings.Cut(v, ":")
			if !strings.Contains(err.Error(), "Windows drive path") || !strings.Contains(err.Error(), `"`+src+`"`) {
				t.Errorf("error %q does not name the drive-path denial of %q", err, src)
			}
		})
	}
	for _, root := range []string{`C:\srv`, "/c/srv", "/mnt/c/srv"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{"/c/srv/data:/d", "/mnt/host/c/srv:/e"}}, Policy{AllowedVolumeRoots: []string{root}}); err != nil {
			t.Errorf("drive alias inside root %q rejected: %v", root, err)
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/c/srv/../Windows:/w"}}, Policy{AllowedVolumeRoots: []string{`C:\srv`}}); err == nil {
		t.Errorf("drive alias traversal out of the root admitted")
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/mnt/c/x:/x"}}, Policy{AllowedVolumeRoots: []string{"/mnt"}}); err == nil {
		t.Errorf("non-alias POSIX root /mnt must not admit drive alias /mnt/c/x")
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/data:/d", "/mnt/cdrom:/m"}}, Policy{}); err != nil {
		t.Errorf("multi-letter first segment must stay a POSIX path: %v", err)
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/c"}}, Policy{}); err != nil {
		t.Errorf("anonymous volume /c rejected: %v", err)
	}
}

func TestValidate_LinuxHostDriveAliasIsPOSIX(t *testing.T) {
	withHostOS(t, "linux")
	if err := Validate(&task.DockerConfig{Volumes: []string{"/c/x:/x", "/mnt/c/x:/x"}}, Policy{}); err != nil {
		t.Errorf("/c/x is an ordinary POSIX path off Windows: %v", err)
	}
}

// TestValidate_DriveSourceResolvingOffDrive pins that a drive source whose
// symlinks resolve to a non-drive path (UNC, volume GUID) is denied.
func TestValidate_DriveSourceResolvingOffDrive(t *testing.T) {
	withHostOS(t, "windows")
	withResolver(t, func(string) (string, error) { return `\\localhost\c$\Windows`, nil })
	for _, v := range []string{`C:\srv\link:/x`, "/c/srv/link:/x"} {
		err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{AllowedVolumeRoots: []string{`C:\srv`}})
		if err == nil || !strings.Contains(err.Error(), "outside a Windows drive path") {
			t.Errorf("%q: expected off-drive resolution denial, got %v", v, err)
		}
	}
}

// TestValidate_DenylistChecksLexicalAndResolved pins that a sensitive
// source is denied whether its lexical or its resolved form is sensitive.
func TestValidate_DenylistChecksLexicalAndResolved(t *testing.T) {
	withHostOS(t, "darwin")
	withResolver(t, prefixResolver(map[string]string{
		"/etc":     "/private/etc",
		"/var/run": "/private/var/run",
		"/proc":    "/Volumes/x/proc",
	}))
	for _, v := range []string{
		"/etc:/x",
		"/etc/hosts:/x",
		"/var/run/docker.sock:/s",
		"/proc:/p",
		"/private/etc:/x",
		"/private/var/run:/x",
	} {
		err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
		if err == nil || !strings.Contains(err.Error(), "volumes") {
			t.Errorf("%q: expected volume rejection, got %v", v, err)
		}
	}
}

// TestValidate_AllowedRootUnderSymlink pins that a POSIX root reached
// through a symlink (macOS /tmp → /private/tmp) admits sources under it.
func TestValidate_AllowedRootUnderSymlink(t *testing.T) {
	withHostOS(t, "darwin")
	withResolver(t, prefixResolver(map[string]string{"/tmp": "/private/tmp"}))
	policy := Policy{AllowedVolumeRoots: []string{"/tmp"}}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/tmp/data:/d", "/private/tmp/x:/x"}}, policy); err != nil {
		t.Errorf("source under symlinked root rejected: %v", err)
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/tmp/../etc:/x"}}, policy); err == nil {
		t.Errorf("traversal out of symlinked root admitted")
	}
}

// TestValidate_DarwinRootCaseHint pins that a darwin denial names the root a
// source matches only case-insensitively, without admitting it.
func TestValidate_DarwinRootCaseHint(t *testing.T) {
	withHostOS(t, "darwin")
	policy := Policy{AllowedVolumeRoots: []string{"/Volumes/Work/data"}}
	err := Validate(&task.DockerConfig{Volumes: []string{"/volumes/work/data/x:/d"}}, policy)
	if err == nil {
		t.Fatal("case-mismatched source admitted")
	}
	if want := `resolved source "/volumes/work/data/x" is under root "/Volumes/Work/data" only when case is ignored`; !strings.Contains(err.Error(), want) {
		t.Errorf("expected case hint %q, got %v", want, err)
	}
	err = Validate(&task.DockerConfig{Volumes: []string{"/srv/other:/d"}}, policy)
	if err == nil {
		t.Fatal("unrelated source admitted")
	}
	if strings.Contains(err.Error(), "case-sensitively") {
		t.Errorf("unrelated source got a case hint: %v", err)
	}
}

// TestValidate_DarwinRootCaseHintOnDenylistDenial pins that the case hint
// survives when another root's symlink target reaches a sensitive path.
func TestValidate_DarwinRootCaseHintOnDenylistDenial(t *testing.T) {
	withHostOS(t, "darwin")
	withResolver(t, prefixResolver(map[string]string{"/srv/link": "/etc"}))
	policy := Policy{AllowedVolumeRoots: []string{"/srv/link", "/ETC"}}
	err := Validate(&task.DockerConfig{Volumes: []string{"/etc/hosts:/x"}}, policy)
	if err == nil {
		t.Fatal("sensitive source admitted")
	}
	if !strings.Contains(err.Error(), "sensitive host path") {
		t.Errorf("expected sensitive-path denial, got %v", err)
	}
	if want := `resolved source "/etc/hosts" is under root "/ETC" only when case is ignored`; !strings.Contains(err.Error(), want) {
		t.Errorf("expected case hint %q, got %v", want, err)
	}
}

// TestValidate_DarwinRootCaseHintNamesResolvedRoot pins that a root folding
// onto the source only through its symlink target is hinted by that target.
func TestValidate_DarwinRootCaseHintNamesResolvedRoot(t *testing.T) {
	withHostOS(t, "darwin")
	withResolver(t, prefixResolver(map[string]string{"/srv/link": "/Data/Share"}))
	policy := Policy{AllowedVolumeRoots: []string{"/srv/link"}}
	err := Validate(&task.DockerConfig{Volumes: []string{"/data/share/x:/x"}}, policy)
	if err == nil {
		t.Fatal("case-mismatched source admitted")
	}
	if want := `resolved source "/data/share/x" is under "/Data/Share" (the resolved form of root "/srv/link") only when case is ignored`; !strings.Contains(err.Error(), want) {
		t.Errorf("expected case hint %q, got %v", want, err)
	}
}

// TestValidate_LetterNamedVolume pins that "x:/data" is the named volume x,
// while a backslash drive prefix is always a host path.
func TestValidate_LetterNamedVolume(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			if err := Validate(&task.DockerConfig{Volumes: []string{"x:/data", "Y:/data"}}, Policy{}); err != nil {
				t.Errorf("single-letter named volume rejected: %v", err)
			}
			if err := Validate(&task.DockerConfig{Volumes: []string{`C:\data`}}, Policy{}); err == nil {
				t.Errorf(`C:\data must be denied as a drive path`)
			}
		})
	}
}

// TestValidate_WindowsHostUNCAndPipeSources pins that UNC and named-pipe
// sources are denied on a Windows daemon, even under root "/".
func TestValidate_WindowsHostUNCAndPipeSources(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{
		"//./pipe/docker_engine:/p",
		"//server/share:/s",
		`\\server\share:/s`,
		`\\.\pipe\docker_engine:/p`,
		"//mnt/c/x:/x",
	} {
		for _, p := range []Policy{{}, {AllowedVolumeRoots: []string{"/"}}} {
			err := Validate(&task.DockerConfig{Volumes: []string{v}}, p)
			if err == nil || !strings.Contains(err.Error(), "UNC or named-pipe") {
				t.Errorf("%q under %v: expected UNC denial, got %v", v, p.AllowedVolumeRoots, err)
			}
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"//c/srv/x:/x"}}, Policy{AllowedVolumeRoots: []string{`C:\srv`}}); err != nil {
		t.Errorf("//c drive alias inside its root rejected: %v", err)
	}
}

func TestValidate_PipeAndEngineSocketNames(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			for _, v := range []string{
				"/srv/docker_engine:/x",
				"/srv/Docker.Sock:/s",
				"/Users/me/Library/Containers/com.docker.docker/Data/docker.raw.sock:/s",
				"/Users/me/.docker/run/docker-cli.sock:/s",
				"/srv/podman-machine-default-api.sock:/s",
			} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
					t.Errorf("%q must be denied", v)
				}
			}
			for _, v := range []string{"/srv/pipeline:/x", "/srv/app.sock:/x"} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err != nil {
					t.Errorf("%q rejected: %v", v, err)
				}
			}
			pipeErr := Validate(&task.DockerConfig{Volumes: []string{"/srv/pipe/x:/x"}}, Policy{})
			if goos == "windows" && pipeErr == nil {
				t.Errorf("pipe segment must be denied on a Windows daemon")
			}
			if goos != "windows" && pipeErr != nil {
				t.Errorf("pipe segment rejected on %s: %v", goos, pipeErr)
			}
		})
	}
}

// TestValidate_DarwinCaseInsensitiveDenylist pins that the denylist ignores
// case on a macOS daemon.
func TestValidate_DarwinCaseInsensitiveDenylist(t *testing.T) {
	withHostOS(t, "darwin")
	for _, v := range []string{"/private/ETC:/x", "/ETC/hosts:/x", "/Var/Run:/x", "/PROC:/p"} {
		err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
		if err == nil || !strings.Contains(err.Error(), "sensitive host path") {
			t.Errorf("%q: expected sensitive-path denial, got %v", v, err)
		}
	}
}

// TestValidate_DriveRootJunction pins that a drive root is also matched in
// its resolved form on a Windows daemon.
func TestValidate_DriveRootJunction(t *testing.T) {
	withHostOS(t, "windows")
	withResolver(t, prefixResolver(map[string]string{"c:/data": "d:/data"}))
	policy := Policy{AllowedVolumeRoots: []string{`C:\data`}}
	if err := Validate(&task.DockerConfig{Volumes: []string{`C:\data\x:/x`, "/c/data/y:/y"}}, policy); err != nil {
		t.Errorf("source under a junctioned drive root rejected: %v", err)
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{`C:\other:/x`}}, policy); err == nil {
		t.Errorf("source outside the junctioned root admitted")
	}
}

// TestValidate_UnresolvableSourceDenied pins that resolution failures other
// than not-exist deny the source.
func TestValidate_UnresolvableSourceDenied(t *testing.T) {
	cases := []struct {
		goos, vol, root string
	}{
		{"linux", "/srv/x:/x", ""},
		{"linux", "/srv/x:/x", "/srv"},
		{"darwin", "/srv/x:/x", ""},
		{"windows", `C:\srv\x:/x`, `C:\srv`},
	}
	for _, c := range cases {
		t.Run(c.goos+" "+c.vol+" "+c.root, func(t *testing.T) {
			withHostOS(t, c.goos)
			var p Policy
			if c.root != "" {
				p.AllowedVolumeRoots = []string{c.root}
			}
			withResolver(t, func(string) (string, error) { return "", fs.ErrPermission })
			err := Validate(&task.DockerConfig{Volumes: []string{c.vol}}, p)
			if err == nil || !strings.Contains(err.Error(), "could not be resolved") {
				t.Errorf("expected resolution denial, got %v", err)
			}
			withResolver(t, func(string) (string, error) { return "", fs.ErrNotExist })
			if err := Validate(&task.DockerConfig{Volumes: []string{c.vol}}, p); err != nil {
				t.Errorf("not-exist must fall back to the lexical path: %v", err)
			}
		})
	}
}

// TestValidate_MissingTailUnderRealRoot pins that a not-yet-existing path
// below an existing allowed root is admitted by the real resolver.
func TestValidate_MissingTailUnderRealRoot(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "missing", "deeper")
	if err := Validate(&task.DockerConfig{Volumes: []string{src + ":/x"}}, Policy{AllowedVolumeRoots: []string{root}}); err != nil {
		t.Errorf("missing tail under real root rejected: %v", err)
	}
}

// TestValidate_AncestorOfSensitiveDenied pins that a parent of a denylisted
// path is denied, while "/" stays the only rule for the root itself.
func TestValidate_AncestorOfSensitiveDenied(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			for _, v := range []string{"/var:/x", "/var/lib:/x", "/private:/x", "/private/var:/x"} {
				err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
				if err == nil || !strings.Contains(err.Error(), "contains sensitive host path") {
					t.Errorf("%q: expected ancestor denial, got %v", v, err)
				}
			}
			for _, v := range []string{"/srv/app:/a", "/home/u/data:/d", "/var/tmp/x:/x", "/opt:/o", "/var/lib/app:/a"} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err != nil {
					t.Errorf("%q rejected: %v", v, err)
				}
			}
		})
	}
}

// TestValidate_LetterNamedVolumeWithOpts pins that "c:/data:ro" is a named
// volume with options off Windows, and a drive path on a Windows daemon.
func TestValidate_LetterNamedVolumeWithOpts(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			if err := Validate(&task.DockerConfig{Volumes: []string{"c:/data:ro", "x:/data:rw,Z", "y:/d:nocopy,rprivate", "c:/data:idmap"}}, Policy{}); err != nil {
				t.Errorf("one-letter named volume with options rejected: %v", err)
			}
			for _, v := range []string{"C:/Users/x:/data:ro", "C:/Users/x:/data", "c:/data:"} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
					t.Errorf("%q must be read as a drive path", v)
				}
			}
		})
	}
	withHostOS(t, "windows")
	if err := Validate(&task.DockerConfig{Volumes: []string{"c:/data:ro"}}, Policy{}); err == nil {
		t.Errorf("c:/data:ro must be a drive path on a Windows daemon")
	}
}

func TestValidate_DriveRelativeSourceDenied(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			for _, v := range []string{"C:foo:/data", "c:..:/x", " D:x:/y:ro", "C::/data"} {
				err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{})
				if err == nil || !strings.Contains(err.Error(), "drive-relative") {
					t.Errorf("%q: expected drive-relative denial, got %v", v, err)
				}
			}
			if err := Validate(&task.DockerConfig{Volumes: []string{"cache:/data"}}, Policy{}); err != nil {
				t.Errorf("named volume rejected: %v", err)
			}
		})
	}
}

func TestValidate_WindowsHostDriveMountParents(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{"/mnt:/x", "/mnt/host:/x", "/host_mnt:/x", "/mnt/host/:/x"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q: parent of host drive mounts must be denied by default", v)
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/mnt/data-disk:/x"}}, Policy{}); err != nil {
		t.Errorf("non-drive /mnt subdir rejected: %v", err)
	}
	withHostOS(t, "linux")
	if err := Validate(&task.DockerConfig{Volumes: []string{"/mnt:/x"}}, Policy{}); err != nil {
		t.Errorf("/mnt on a linux host rejected: %v", err)
	}
}

func TestValidate_WindowsHostDriveMountParentsUnderRoot(t *testing.T) {
	withHostOS(t, "windows")
	for _, root := range []string{"/mnt", "/"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{"/mnt:/x"}}, Policy{AllowedVolumeRoots: []string{root}}); err == nil {
			t.Errorf("/mnt admitted under POSIX root %q on a Windows daemon", root)
		}
	}
}

func TestValidate_DanglingSymlinkDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sources are not host paths on a Windows daemon")
	}
	root := t.TempDir()
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "missing", "target"), link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	for _, p := range []Policy{{}, {AllowedVolumeRoots: []string{root}}} {
		err := Validate(&task.DockerConfig{Volumes: []string{link + "/x:/x"}}, p)
		if err == nil || !strings.Contains(err.Error(), "missing target") {
			t.Errorf("policy %+v: expected dangling-symlink denial, got %v", p, err)
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{filepath.Join(root, "new", "dir") + ":/x"}}, Policy{AllowedVolumeRoots: []string{root}}); err != nil {
		t.Errorf("missing path without a symlink rejected: %v", err)
	}
}

func TestValidate_WindowsHostDockerDesktopDriveMounts(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{
		"/run/desktop/mnt/host/c/Windows:/w",
		"/run/desktop/mnt/host:/x",
		"/mnt/wsl/docker-desktop-bind-mounts/Ubuntu/abc:/x",
		"/mnt/wsl:/x",
	} {
		for _, root := range []string{"/", "/run", "/mnt"} {
			if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{AllowedVolumeRoots: []string{root}}); err == nil {
				t.Errorf("%q admitted under POSIX root %q on a Windows daemon", v, root)
			}
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/run/desktop/mnt/host/c/srv/x:/x"}}, Policy{AllowedVolumeRoots: []string{`C:\srv`}}); err != nil {
		t.Errorf("Docker Desktop drive alias inside its drive root rejected: %v", err)
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/:/x"}}, Policy{AllowedVolumeRoots: []string{"/"}}); err == nil {
		t.Errorf("/ admitted under root / on a Windows daemon")
	}
}

func TestValidate_EngineStateDirsDenied(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			for _, v := range []string{
				"/Users/me/.docker/run:/r",
				"/Users/me/.docker:/r",
				"/Users/me/Library/Containers/com.docker.docker:/c",
				"/home/u/.local/share/containers/podman/machine:/m",
				"/home/u/.config/containers:/c",
			} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
					t.Errorf("%q must be denied", v)
				}
			}
			if err := Validate(&task.DockerConfig{Volumes: []string{"/home/u/docker-projects:/p"}}, Policy{}); err != nil {
				t.Errorf("ordinary path rejected: %v", err)
			}
		})
	}
}

func TestValidate_DarwinDenylistAdditions(t *testing.T) {
	withHostOS(t, "darwin")
	for _, v := range []string{"/var/root:/r", "/private/var/root:/r", "/System/Volumes/Data/private/etc:/x", "/system/volumes/data:/x"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q must be denied on macOS", v)
		}
	}
}

// TestValidate_AllowedRootsCaseSensitive pins that allowed_volume_roots
// compare case-sensitively on every OS, while the denylist still folds case
// on macOS.
func TestValidate_AllowedRootsCaseSensitive(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			policy := Policy{AllowedVolumeRoots: []string{"/Volumes/Work/data"}}
			if err := Validate(&task.DockerConfig{Volumes: []string{"/Volumes/Work/data/x:/x"}}, policy); err != nil {
				t.Errorf("exact-case source under its root rejected: %v", err)
			}
			for _, v := range []string{"/Volumes/Work/DATA/x:/x", "/volumes/work/data/x:/x"} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, policy); err == nil || !strings.Contains(err.Error(), "outside the configured") {
					t.Errorf("%q: expected out-of-roots rejection, got %v", v, err)
				}
			}
		})
	}
	withHostOS(t, "darwin")
	for _, v := range []string{"/private/ETC:/x", "/ETC/hosts:/x"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil || !strings.Contains(err.Error(), "sensitive host path") {
			t.Errorf("%q: expected case-folded denylist denial on macOS, got %v", v, err)
		}
	}
}

// TestValidate_AllowedRootsOrderIndependent pins that a source is admitted
// when any root admits it, even if an earlier root matches only through its
// symlink target and fails the denylist.
func TestValidate_AllowedRootsOrderIndependent(t *testing.T) {
	withHostOS(t, "linux")
	withResolver(t, prefixResolver(map[string]string{"/srv/link": "/etc"}))
	vol := &task.DockerConfig{Volumes: []string{"/etc/hosts:/x"}}
	for _, roots := range [][]string{{"/srv/link", "/etc"}, {"/etc", "/srv/link"}} {
		if err := Validate(vol, Policy{AllowedVolumeRoots: roots}); err != nil {
			t.Errorf("roots %v: source admitted by a root was rejected: %v", roots, err)
		}
	}
	err := Validate(vol, Policy{AllowedVolumeRoots: []string{"/srv/link"}})
	if err == nil || !strings.Contains(err.Error(), "sensitive host path") {
		t.Errorf("sensitive target through a symlinked root alone: expected denylist denial, got %v", err)
	}
	want := `docker.volumes source "/etc/hosts" resolves to sensitive host path "/etc/hosts"; it is under allowed root "/srv/link" only through that root's symlink target "/etc", so list the path itself (or a directory containing it) as a root to allow it`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("symlinked-root denial: expected %q, got %v", want, err)
	}
	if err != nil && strings.Contains(err.Error(), "allow explicitly") {
		t.Errorf("symlinked-root denial kept the allow-explicitly suffix: %v", err)
	}
	withResolver(t, prefixResolver(map[string]string{"/srv/a": "/etc", "/srv/b": "/etc"}))
	err = Validate(vol, Policy{AllowedVolumeRoots: []string{"/srv/a", "/srv/b"}})
	if err == nil || !strings.Contains(err.Error(), `under allowed root "/srv/a" only through`) || strings.Contains(err.Error(), `"/srv/b"`) {
		t.Errorf("two symlinked roots: expected the first root's denial, got %v", err)
	}
	withResolver(t, prefixResolver(map[string]string{"/srv/link": "/etc"}))
	err = Validate(vol, Policy{AllowedVolumeRoots: []string{"/srv/link", "/srv/other"}})
	if err == nil || !strings.Contains(err.Error(), "sensitive host path") {
		t.Errorf("no root admits: expected the remembered denylist denial, got %v", err)
	}
}

// TestValidate_SymlinkedRootEngineSocketNoAllowHint pins that an engine
// socket reached only through a symlinked root gets no allowlist suggestion.
func TestValidate_SymlinkedRootEngineSocketNoAllowHint(t *testing.T) {
	withHostOS(t, "linux")
	withResolver(t, prefixResolver(map[string]string{"/srv/link": "/opt/engine"}))
	vol := &task.DockerConfig{Volumes: []string{"/opt/engine/docker.sock:/s"}}
	err := Validate(vol, Policy{AllowedVolumeRoots: []string{"/srv/link"}})
	if err == nil || !strings.Contains(err.Error(), "control socket") {
		t.Fatalf("expected control-socket denial, got %v", err)
	}
	if !strings.Contains(err.Error(), `under allowed root "/srv/link" only through that root's symlink target "/opt/engine"`) {
		t.Errorf("expected the symlinked-root explanation, got %v", err)
	}
	for _, bad := range []string{"list the path itself", "to allow it", "allow explicitly", "allowed_volume_roots"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("engine socket denial suggests allowlisting (%q): %v", bad, err)
		}
	}
}

// fakeInfo is an fs.FileInfo carrying only a mode.
type fakeInfo struct{ mode fs.FileMode }

func (f fakeInfo) Name() string       { return "" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

func TestValidate_DriveSourceThroughDanglingLink(t *testing.T) {
	withHostOS(t, "windows")
	prevL, prevS := lstat, stat
	t.Cleanup(func() { lstat, stat = prevL, prevS })
	link := filepath.FromSlash("c:/srv/link")
	for _, mode := range []fs.FileMode{fs.ModeSymlink, fs.ModeDir | fs.ModeIrregular} {
		lstat = func(p string) (fs.FileInfo, error) {
			switch p {
			case filepath.FromSlash("c:/srv"):
				return fakeInfo{fs.ModeDir}, nil
			case link:
				return fakeInfo{mode}, nil
			}
			return nil, fs.ErrNotExist
		}
		stat = func(p string) (fs.FileInfo, error) {
			if p == link {
				return nil, fs.ErrNotExist
			}
			return lstat(p)
		}
		err := Validate(&task.DockerConfig{Volumes: []string{`C:\srv\link\x:/x`}}, Policy{AllowedVolumeRoots: []string{`C:\srv`}})
		if err == nil || !strings.Contains(err.Error(), "missing target") {
			t.Errorf("mode %v: expected dangling-link denial, got %v", mode, err)
		}
		if err := Validate(&task.DockerConfig{Volumes: []string{`C:\srv\other\x:/x`}}, Policy{AllowedVolumeRoots: []string{`C:\srv`}}); err != nil {
			t.Errorf("missing path without a link rejected: %v", err)
		}
	}
}

func TestValidate_EngineHomeDirsAnchoredToHome(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			for _, v := range []string{
				"/Users/me/Library/Containers:/c",
				"/Users/me/Library:/l",
				"/home/u/.local/share:/s",
				"/home/u/.local:/s",
				"/home/u/.config:/c",
				"/home/u/.local/share/docker:/d",
				"/Users/me/.colima/default:/c",
				"/Users/me/.rd:/r",
				"/Users/me/.lima:/l",
			} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
					t.Errorf("%q must be denied", v)
				}
			}
			for _, v := range []string{
				"/srv/app/.docker/nginx.conf:/etc/nginx/nginx.conf",
				"/home/u/projects/app/.docker:/d",
				"/home/u/projects:/p",
				"/Users/me/code:/c",
			} {
				if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err != nil {
					t.Errorf("%q rejected: %v", v, err)
				}
			}
		})
	}
}

func TestValidate_WindowsHostDriveMountDirChildren(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{
		"/mnt/host/wsl/docker-desktop-bind-mounts/x:/x",
		"/run/desktop/mnt/host/wsl/Ubuntu:/x",
		"/host_mnt/wsl:/x",
	} {
		for _, root := range []string{"/", "/mnt", "/run"} {
			if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{AllowedVolumeRoots: []string{root}}); err == nil {
				t.Errorf("%q admitted under POSIX root %q on a Windows daemon", v, root)
			}
		}
	}
}

func TestValidate_WindowsHostBackslashInPOSIXSource(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{`/\\server\share:/s`, `/\\.\pipe\docker_engine:/p`, `/c\Windows:/w`} {
		for _, p := range []Policy{{}, {AllowedVolumeRoots: []string{"/"}}} {
			if err := Validate(&task.DockerConfig{Volumes: []string{v}}, p); err == nil {
				t.Errorf("%q admitted with policy %+v on a Windows daemon", v, p)
			}
		}
	}
}

func TestValidate_FedoraAtomicHomeEngineDirs(t *testing.T) {
	withHostOS(t, "linux")
	for _, v := range []string{"/var/home/u/.local/share/docker:/d", "/var/home/u/.docker:/d", "/var/home/u/.local:/l"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q must be denied", v)
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/var/home/u/code:/c"}}, Policy{}); err != nil {
		t.Errorf("ordinary /var/home path rejected: %v", err)
	}
}

func TestValidate_WhitespaceAroundSourceDenied(t *testing.T) {
	for _, v := range []string{"/srv/evil :/x", " /srv/x:/x", "/srv/x\t:/x", "\t/srv/x:/x"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q: whitespace around the source must be denied", v)
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/my dir:/x"}}, Policy{}); err != nil {
		t.Errorf("inner space rejected: %v", err)
	}
}

func TestValidate_OtherRuntimeSockets(t *testing.T) {
	for _, v := range []string{"/srv/containerd/containerd.sock:/s", "/srv/crio.sock:/s", "/srv/buildkitd.sock:/s"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q must be denied", v)
		}
	}
}

// TestValidate_LetterThenDriveDestIsDriveRelative pins that "v:C:\data" is
// denied: podman on Windows reads "v:C" as a drive-relative source.
func TestValidate_LetterThenDriveDestIsDriveRelative(t *testing.T) {
	if err := Validate(&task.DockerConfig{Volumes: []string{`v:C:\data`}}, Policy{}); err == nil || !strings.Contains(err.Error(), "drive-relative") {
		t.Errorf("expected drive-relative denial, got %v", err)
	}
}

func TestValidate_WindowsHostUNCAliasTraversalDenied(t *testing.T) {
	withHostOS(t, "windows")
	for _, v := range []string{"//c/../pipe/docker_engine:/x", "//c/x/../../server/share:/x"} {
		for _, p := range []Policy{{}, {AllowedVolumeRoots: []string{"/"}}} {
			if err := Validate(&task.DockerConfig{Volumes: []string{v}}, p); err == nil {
				t.Errorf("%q admitted with policy %+v", v, p)
			}
		}
	}
}

func TestValidate_OtherRuntimeStateDirs(t *testing.T) {
	for _, v := range []string{"/var/lib/containerd:/x", "/var/lib/buildkit/x:/x", "/var/lib/cri-o:/x", "/var/snap/docker:/x", "/var/snap:/x"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q must be denied", v)
		}
	}
}

func TestValidate_EngineHomeDirsCaseSensitiveOffDarwin(t *testing.T) {
	withHostOS(t, "linux")
	if err := Validate(&task.DockerConfig{Volumes: []string{"/home/u/.Docker:/x"}}, Policy{}); err != nil {
		t.Errorf("/home/u/.Docker rejected on a case-sensitive host: %v", err)
	}
	withHostOS(t, "darwin")
	if err := Validate(&task.DockerConfig{Volumes: []string{"/Users/me/.Docker:/x"}}, Policy{}); err == nil {
		t.Errorf("/Users/me/.Docker must be denied on macOS")
	}
}

func TestValidate_SymlinkedRootDoesNotWiden(t *testing.T) {
	withHostOS(t, "linux")
	withResolver(t, prefixResolver(map[string]string{"/tmp/shared": "/"}))
	for _, v := range []string{"/var/run/docker.sock:/s", "/etc:/x"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{AllowedVolumeRoots: []string{"/tmp/shared"}}); err == nil {
			t.Errorf("%q admitted through a root symlinked to /", v)
		}
	}
	withResolver(t, prefixResolver(map[string]string{"/tmp/shared": "/srv"}))
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/data:/d"}}, Policy{AllowedVolumeRoots: []string{"/tmp/shared"}}); err != nil {
		t.Errorf("source under a symlinked root's target rejected: %v", err)
	}
}

func TestValidate_DriveJunctionRootToDriveRootDoesNotWiden(t *testing.T) {
	withHostOS(t, "windows")
	withResolver(t, func(p string) (string, error) {
		if strings.EqualFold(filepath.ToSlash(p), "c:/data") {
			return `C:\`, nil
		}
		return "", fs.ErrNotExist
	})
	if err := Validate(&task.DockerConfig{Volumes: []string{`C:\Windows:/w`}}, Policy{AllowedVolumeRoots: []string{`C:\data`}}); err == nil {
		t.Errorf("junction root to C:\\ admitted C:\\Windows")
	}
}

func TestValidate_OrbStackAndPodmanMachineDirs(t *testing.T) {
	withHostOS(t, "darwin")
	for _, v := range []string{"/Users/alice/.orbstack/run:/s", "/var/folders/ab/xyz/T/podman:/s", "/private/var/folders/ab/xyz/T:/t", "/var/folders:/f"} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q must be denied on macOS", v)
		}
	}
}

func TestValidate_WindowsHostWSLg(t *testing.T) {
	withHostOS(t, "windows")
	if err := Validate(&task.DockerConfig{Volumes: []string{"/mnt/wslg:/x"}}, Policy{}); err == nil {
		t.Errorf("/mnt/wslg must be denied on a Windows daemon")
	}
}

func TestValidate_EngineDirsOutsideStandardHomes(t *testing.T) {
	withHostOS(t, "linux")
	for _, v := range []string{
		"/home/CORP/alice/.docker/desktop:/s",
		"/var/lib/jenkins/.docker/run:/s",
		"/var/lib/jenkins/.docker/config.json:/c",
		"/opt/u/.local/share/containers/storage:/s",
		"/srv/svc/.config/containers:/c",
	} {
		if err := Validate(&task.DockerConfig{Volumes: []string{v}}, Policy{}); err == nil {
			t.Errorf("%q must be denied", v)
		}
	}
	if err := Validate(&task.DockerConfig{Volumes: []string{"/srv/app/.docker/nginx.conf:/etc/nginx/nginx.conf"}}, Policy{}); err != nil {
		t.Errorf("project .docker file rejected: %v", err)
	}
}
