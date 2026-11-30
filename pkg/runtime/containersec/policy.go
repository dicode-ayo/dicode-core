// Package containersec enforces a security floor on container host
// configuration coming from untrusted task.yaml files (issue #380).
//
// Task specs live in watched git repos: anyone who can push a task can
// request arbitrary host config. PR #296 made network_mode, cap_add,
// security_opt, volumes, read_only and user configurable per task; without
// a floor, a malicious task escapes to the host trivially — bind-mount /,
// mount the docker/podman control socket, join the host network namespace,
// add CAP_SYS_ADMIN, or disable seccomp/AppArmor/SELinux.
//
// Validate rejects such configs before container creation, in both the
// docker and podman runtimes. The zero-value Policy denies everything
// dangerous (default-deny); operators opt in explicitly via the
// container_security block in dicode.yaml (see pkg/config).
package containersec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"

	"github.com/dicode/dicode/internal/pathguard"
	"github.com/dicode/dicode/pkg/task"
)

// Policy describes which dangerous container host-config escapes an
// operator has explicitly allowed. The zero value denies everything.
type Policy struct {
	// AllowHostNetwork permits network_mode values that join the host's (or
	// another container's) network namespace: "host", "container:<id>",
	// "ns:<path>".
	AllowHostNetwork bool

	// AllowInsecureSecurityOpt permits security_opt entries that disable a
	// kernel sandbox layer: seccomp=unconfined, apparmor=unconfined,
	// label=disable, systempaths=unconfined, unmask=…
	AllowInsecureSecurityOpt bool

	// AllowedCapAdd lists Linux capabilities (case-insensitive, with or
	// without the CAP_ prefix) that tasks may cap_add even though they are
	// on the dangerous list. "ALL" permits every capability, including
	// cap_add: ["ALL"] itself.
	AllowedCapAdd []string

	// AllowedVolumeRoots lists host directories under which bind-mount
	// sources are allowed. When non-empty the policy switches to strict
	// allowlist mode: every bind-mount source must resolve — after symlink
	// and ".." cleaning — inside one of these roots (an explicitly listed
	// root overrides the built-in denylist). When empty (the default),
	// bind mounts are allowed except for the built-in sensitive-path
	// denylist: sensitiveVolumeRoots and their parents, and control-socket
	// or named-pipe paths (see checkSensitivePOSIX).
	//
	// POSIX sources and roots ("/srv/x") are compared in the container
	// engine's namespace on every daemon OS. Windows drive-letter sources
	// ("C:\srv\x") are denied unless a drive-letter root covers them; a
	// POSIX root never matches a drive source, nor the reverse. On a
	// Windows daemon the POSIX drive aliases (/c/x, //c/x, /mnt/c/x,
	// /mnt/host/c/x, /run/desktop/mnt/host/c/x, /host_mnt/c/x) count as
	// drive paths, as sources and as roots.
	AllowedVolumeRoots []string
}

// dangerousCapAdd lists capabilities that enable container escape or host
// tampering. Names are normalized (upper-case, no CAP_ prefix).
var dangerousCapAdd = map[string]bool{
	"ALL":             true,
	"SYS_ADMIN":       true, // mount, namespaces — the classic escape cap
	"SYS_PTRACE":      true, // trace/inject into host pids
	"SYS_MODULE":      true, // load kernel modules
	"SYS_RAWIO":       true, // raw device access
	"SYS_BOOT":        true, // reboot the host
	"SYS_TIME":        true, // change host clock
	"NET_ADMIN":       true, // reconfigure host networking (with host netns)
	"DAC_READ_SEARCH": true, // bypass read permission checks (open_by_handle_at escape)
	"DAC_OVERRIDE":    true, // bypass file permission checks
	"BPF":             true, // load eBPF programs
	"SYSLOG":          true, // read kernel logs (kaslr leaks)
}

// sensitiveVolumeRoots are host paths (and everything under them) that must
// never be bind-mounted into a task container unless the operator lists an
// explicit allowed root that covers them.
var sensitiveVolumeRoots = []string{
	"/",
	"/proc",
	"/sys",
	"/etc",
	"/dev",
	"/boot",
	"/root",
	"/run",             // docker.sock, podman.sock, dbus, sshd agent sockets, …
	"/var/run",         // symlink to /run on modern systems; listed for hosts where EvalSymlinks can't resolve it
	"/private/etc",     // macOS target of /etc
	"/private/var/run", // macOS target of /var/run
	"/var/root",        // macOS root home
	"/private/var/root",
	"/System/Volumes/Data", // macOS firmlinked Data volume, which EvalSymlinks doesn't resolve
	"/var/lib/docker",
	"/var/lib/containers",
	"/var/lib/containerd",
	"/var/lib/buildkit",
	"/var/lib/cri-o",
	"/var/snap/docker", // snap-packaged docker state
}

// namedVolumeRe matches a docker/podman named volume (as opposed to a host
// path bind mount). Named volumes are runtime-managed and safe.
var namedVolumeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Validate checks the task's container host configuration against the
// policy and returns an error describing every violation when the config
// requests a dangerous escape that the operator has not allowed. A nil
// DockerConfig validates trivially. Both the docker and podman runtimes
// call this before creating a container; a non-nil error aborts the run.
func Validate(cfg *task.DockerConfig, p Policy) error {
	if cfg == nil {
		return nil
	}
	var violations []string

	if v := checkNetworkMode(cfg.NetworkMode, p); v != "" {
		violations = append(violations, v)
	}
	violations = append(violations, checkCapAdd(cfg.CapAdd, p)...)
	violations = append(violations, checkSecurityOpt(cfg.SecurityOpt, p)...)
	violations = append(violations, checkVolumes(cfg.Volumes, p)...)

	if len(violations) == 0 {
		return nil
	}
	return fmt.Errorf("container security policy: %s — dangerous host config is denied by default; an operator can opt in via the container_security block in dicode.yaml",
		strings.Join(violations, "; "))
}

func checkNetworkMode(mode string, p Policy) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	dangerous := m == "host" || strings.HasPrefix(m, "container:") || strings.HasPrefix(m, "ns:")
	if dangerous && !p.AllowHostNetwork {
		return fmt.Sprintf("docker.network_mode %q joins a host/container namespace (allow with container_security.allow_host_network)", mode)
	}
	return ""
}

// NormalizeCap upper-cases a capability name and strips an optional CAP_
// prefix so CAP_SYS_ADMIN, sys_admin and SYS_ADMIN compare equal.
func NormalizeCap(c string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "CAP_")
}

func checkCapAdd(caps []string, p Policy) []string {
	allowed := make(map[string]bool, len(p.AllowedCapAdd))
	for _, a := range p.AllowedCapAdd {
		allowed[NormalizeCap(a)] = true
	}
	var violations []string
	for _, c := range caps {
		n := NormalizeCap(c)
		if !dangerousCapAdd[n] {
			continue
		}
		if allowed[n] || allowed["ALL"] {
			continue
		}
		violations = append(violations, fmt.Sprintf("docker.cap_add %q can enable container escape (allow with container_security.allowed_cap_add)", c))
	}
	return violations
}

func checkSecurityOpt(opts []string, p Policy) []string {
	var violations []string
	for _, o := range opts {
		// Canonicalize: lower-case, strip all internal whitespace (so
		// "seccomp = unconfined" can't slip past the exact match), then
		// normalize the first ":" to "=" (Docker historically accepted ":"
		// as the key/value separator) so seccomp:unconfined is caught.
		canon := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(o)), " ", "")
		canon = strings.Replace(canon, ":", "=", 1)
		dangerous := canon == "seccomp=unconfined" ||
			canon == "apparmor=unconfined" ||
			canon == "label=disable" ||
			canon == "systempaths=unconfined" ||
			strings.HasPrefix(canon, "unmask=")
		if dangerous && !p.AllowInsecureSecurityOpt {
			violations = append(violations, fmt.Sprintf("docker.security_opt %q disables a kernel sandbox layer (allow with container_security.allow_insecure_security_opt)", o))
		}
	}
	return violations
}

func checkVolumes(volumes []string, p Policy) []string {
	var violations []string
	for _, v := range volumes {
		if msg := checkVolume(v, p); msg != "" {
			violations = append(violations, msg)
		}
	}
	return violations
}

// checkVolume validates a single "source:container[:opts]" volume spec.
// Returns "" when the spec is allowed, otherwise a violation message.
func checkVolume(spec string, p Policy) string {
	if driveRelRe.MatchString(strings.TrimLeft(spec, " \t")) {
		return fmt.Sprintf("docker.volumes source in %q is a drive-relative Windows path; bind-mount sources must be absolute", spec)
	}
	src, hasDest := splitVolumeSpec(spec)
	if src != strings.TrimSpace(src) {
		// Engines don't trim, so the policy would judge a different path.
		return fmt.Sprintf("docker.volumes source %q has leading or trailing whitespace", src)
	}
	if src == "" {
		return ""
	}
	if hostOS == "windows" && (strings.HasPrefix(src, "//") || strings.HasPrefix(src, `\\`)) && !(uncDriveAliasRe.MatchString(src) && !strings.Contains(src+"/", "/../")) {
		return fmt.Sprintf("docker.volumes source %q is a UNC or named-pipe path; such host paths are always denied", src)
	}
	if isDrivePath(src) {
		return checkDriveVolume(src, normalizeDrivePath(src), p)
	}
	if !hasDest {
		// Anonymous volume ("/data") — the runtime manages storage itself;
		// no host path is exposed.
		return ""
	}
	if !strings.HasPrefix(src, "/") {
		if namedVolumeRe.MatchString(src) {
			return "" // named volume, runtime-managed
		}
		// Relative path (./x, ../x, ~/x). Podman bind-mounts these relative
		// to the daemon CWD — reject so traversal can't sidestep the
		// absolute-path checks below.
		return fmt.Sprintf("docker.volumes source %q is a relative host path; bind-mount sources must be absolute", src)
	}

	if hostOS == "windows" && strings.Contains(src, `\`) {
		return fmt.Sprintf("docker.volumes source %q mixes a POSIX path with backslashes; such sources are denied on a Windows daemon", src)
	}
	cleaned := path.Clean(src)
	if drive, ok := driveAlias(cleaned); ok {
		return checkDriveVolume(src, drive, p)
	}
	if hostOS == "windows" && exposesDriveMounts(cleaned) {
		return fmt.Sprintf("docker.volumes source %q contains the Windows host drive mounts; mount a drive path under a drive-letter allowed root instead", src)
	}
	resolved, err := resolvePOSIXSource(cleaned)
	if err != nil {
		return fmt.Sprintf("docker.volumes source %q could not be resolved: %v", src, err)
	}

	if len(p.AllowedVolumeRoots) > 0 {
		// Roots compare case-sensitively on every OS.
		denied, caseHint := "", ""
		for _, root := range p.AllowedVolumeRoots {
			if !strings.HasPrefix(root, "/") {
				continue
			}
			root = path.Clean(root)
			if within(root, resolved) {
				return ""
			}
			r, err := resolvePOSIXSource(root)
			// A root matched only through its symlink target must not widen
			// to a filesystem root or past the denylist.
			if err == nil && r != "/" && within(r, resolved) {
				if msg, hint := sensitivePOSIX(src, resolved); msg != "" {
					if denied == "" {
						denied = fmt.Sprintf("%s; it is under allowed root %q only through that root's symlink target %q", msg, root, r)
						if hint != "" {
							denied += ", so list the path itself (or a directory containing it) as a root to allow it"
						}
					}
					continue
				}
				return ""
			}
			if hostOS == "darwin" && caseHint == "" {
				if withinFold(root, resolved) {
					caseHint = fmt.Sprintf("root %q", root)
				} else if err == nil && r != "/" && withinFold(r, resolved) {
					caseHint = fmt.Sprintf("%q (the resolved form of root %q)", r, root)
				}
			}
		}
		msg := denied
		if msg == "" {
			msg = fmt.Sprintf("docker.volumes source %q (resolved %q) is outside the configured container_security.allowed_volume_roots", src, resolved)
		}
		if caseHint != "" {
			msg += fmt.Sprintf("; roots compare case-sensitively and the resolved source %q is under %s only when case is ignored", resolved, caseHint)
		}
		return msg
	}

	// Both forms are checked: resolution can move a sensitive path out of
	// the denylist (macOS /etc → /private/etc).
	for _, cand := range []string{cleaned, resolved} {
		if msg := checkSensitivePOSIX(src, cand); msg != "" {
			return msg
		}
	}
	return ""
}

const allowExplicitHint = " (allow explicitly with container_security.allowed_volume_roots)"

// checkSensitivePOSIX matches one form of a POSIX source against the
// built-in denylist and the control-socket names.
func checkSensitivePOSIX(src, cand string) string {
	msg, hint := sensitivePOSIX(src, cand)
	return msg + hint
}

// sensitivePOSIX is checkSensitivePOSIX with the allowed_volume_roots hint
// returned separately; hint is "" for the engine socket, state-dir and
// named-pipe denials, which carry no allowlist suggestion.
func sensitivePOSIX(src, cand string) (msg, hint string) {
	key := cand
	if hostOS == "darwin" {
		key = strings.ToLower(cand) // APFS is case-insensitive
	}
	if key == "/" {
		return fmt.Sprintf("docker.volumes source %q bind-mounts the host root filesystem", src), " (allow specific paths with container_security.allowed_volume_roots)"
	}
	for _, root := range sensitiveVolumeRoots {
		if root == "/" {
			continue
		}
		if hostOS == "darwin" {
			root = strings.ToLower(root)
		}
		if within(root, key) {
			return fmt.Sprintf("docker.volumes source %q resolves to sensitive host path %q", src, cand), allowExplicitHint
		}
		if within(key, root) {
			return fmt.Sprintf("docker.volumes source %q resolves to %q, which contains sensitive host path %q", src, cand, root), allowExplicitHint
		}
	}
	// Control sockets relocated outside the standard dirs (e.g. a custom
	// DOCKER_HOST socket path) are still recognizable by name.
	if hostOS == "darwin" && darwinTmpPodmanRe.MatchString(key) {
		return fmt.Sprintf("docker.volumes source %q resolves to or contains the podman machine socket directory (%q)", src, cand), ""
	}
	if inEngineStateDir(key) {
		return fmt.Sprintf("docker.volumes source %q resolves into a container-engine state or socket directory (%q)", src, cand), ""
	}
	if isEngineSocketName(path.Base(cand)) {
		return fmt.Sprintf("docker.volumes source %q resolves to a container-runtime control socket (%q)", src, cand), ""
	}
	if hostOS == "windows" && strings.Contains(strings.ToLower(cand)+"/", "/pipe/") {
		return fmt.Sprintf("docker.volumes source %q resolves to a named-pipe path (%q)", src, cand), ""
	}
	return "", ""
}

// darwinTmpPodmanRe matches the lower-cased macOS per-user temp dir's podman
// socket directory ($TMPDIR/podman) and its parents below /var/folders.
var darwinTmpPodmanRe = regexp.MustCompile(`^/(?:private/)?var/folders(?:/[^/]+(?:/[^/]+(?:/t(?:/podman(?:/.*)?)?)?)?)?$`)

// engineHomeDirs are per-user directories, relative to a home directory,
// that hold engine sockets and state: Docker Desktop, rootless docker,
// podman, Colima, Rancher Desktop and Lima.
var engineHomeDirs = []string{
	".docker",
	"Library/Containers/com.docker.docker",
	".local/share/containers",
	".local/share/docker",
	".config/containers",
	".colima",
	".rd",
	".lima",
	".orbstack",
}

// engineStateSegments match engine socket and state dirs anywhere in a path,
// so homes outside homeRe (/home/DOMAIN/user, /var/lib/<svc>) are covered.
// A bare ".docker" is only matched under homeRe, since projects use it too.
var engineStateSegments = []string{
	"/.docker/run/", "/.docker/desktop/", "/.docker/config.json/", "/.docker/contexts/",
	"/com.docker.docker/", "/.local/share/containers/", "/.local/share/docker/",
	"/.config/containers/", "/.colima/", "/.rd/", "/.lima/", "/.orbstack/",
}

// homeRe splits a path under /home/<user>, /Users/<user> or
// /var/home/<user> (Fedora Atomic) into the home directory and the rest.
var homeRe = regexp.MustCompile(`^(/(?:home|[Uu]sers|var/home)/[^/]+)(/.*)?$`)

// inEngineStateDir reports whether p (lower-cased on a macOS daemon) is
// inside an engine state dir, or is, or is a strict parent below the home
// directory of, a per-user engine directory. The home itself is not matched.
func inEngineStateDir(p string) bool {
	for _, seg := range engineStateSegments {
		if strings.Contains(p+"/", seg) {
			return true
		}
	}
	m := homeRe.FindStringSubmatch(p)
	if m == nil || m[2] == "" {
		return false
	}
	for _, d := range engineHomeDirs {
		full := m[1] + "/" + d
		if hostOS == "darwin" {
			full = strings.ToLower(full)
		}
		if within(full, p) || within(p, full) {
			return true
		}
	}
	return false
}

// isEngineSocketName reports whether base names a docker/podman control
// socket or pipe: docker.sock, docker.raw.sock, podman-machine-default-api.sock,
// docker_engine, …
func isEngineSocketName(base string) bool {
	b := strings.ToLower(base)
	if b == "docker_engine" {
		return true
	}
	if !strings.HasSuffix(b, ".sock") {
		return false
	}
	for _, n := range []string{"docker", "podman", "containerd", "crio", "buildkit"} {
		if strings.Contains(b, n) {
			return true
		}
	}
	return false
}

// checkDriveVolume validates a bind-mount source naming a Windows drive path
// (drive, normalized). The built-in denylist is POSIX-only, so such sources
// are denied unless an operator lists a drive-letter allowed root covering
// them.
func checkDriveVolume(src, drive string, p Policy) string {
	if len(p.AllowedVolumeRoots) == 0 {
		if !isDrivePath(src) {
			return fmt.Sprintf("docker.volumes source %q names Windows drive path %q; host-path bind mounts of Windows drive paths are denied by default (allow with container_security.allowed_volume_roots)", src, drive)
		}
		return fmt.Sprintf("docker.volumes source %q is a Windows drive path; host-path bind mounts of Windows drive paths are denied by default (allow with container_security.allowed_volume_roots)", src)
	}
	resolved, msg := resolveDriveSource(src, drive)
	if msg != "" {
		return msg
	}
	for _, root := range p.AllowedVolumeRoots {
		r, ok := driveRoot(root)
		if !ok {
			continue
		}
		if within(r, resolved) {
			return ""
		}
		if rr, msg := resolveDriveSource(root, r); msg == "" && len(rr) > len("c:/") && within(rr, resolved) {
			return ""
		}
	}
	return fmt.Sprintf("docker.volumes source %q (resolved %q) is outside the configured container_security.allowed_volume_roots", src, resolved)
}

// driveRoot returns the normalized drive path an allowed root covers: a
// drive-letter root, or on a Windows daemon a POSIX drive alias.
func driveRoot(root string) (string, bool) {
	if isDrivePath(root) {
		return normalizeDrivePath(root), true
	}
	if strings.HasPrefix(root, "/") {
		return driveAlias(path.Clean(root))
	}
	return "", false
}

// splitVolumeSpec returns the source of a volume spec and whether the spec
// names a destination. A drive prefix belongs to the source: "C:\x" always,
// "C:/x" only when another ":" follows. "x:/data" is read as the named volume
// x, and so is "x:/data:ro" off Windows when only mount options follow.
func splitVolumeSpec(spec string) (src string, hasDest bool) {
	s := spec
	drive := ""
	if driveRe.MatchString(s) && (s[2] == '\\' || (strings.Contains(s[3:], ":") && !isNamedWithOpts(s))) {
		drive, s = s[:2], s[2:]
	}
	src, _, hasDest = strings.Cut(s, ":")
	return drive + src, hasDest
}

// isNamedWithOpts reports whether "x:/dest:opts" is, on a non-Windows
// daemon, a one-letter named volume with mount options.
func isNamedWithOpts(s string) bool {
	if hostOS == "windows" {
		return false
	}
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return false
	}
	return parts[2] != "" && !strings.ContainsAny(parts[2], `/\`)
}

// hostOS is the daemon's OS. It decides which source form names the host's
// native filesystem and so is eligible for symlink resolution.
var hostOS = goruntime.GOOS

// resolveExisting canonicalizes symlinks on the longest existing ancestor.
var resolveExisting = pathguard.ResolveExisting

// driveRe matches a Windows drive-letter absolute path prefix.
var driveRe = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// driveAliasRe matches the POSIX spellings engines on a Windows daemon use
// for a host drive: /c (Docker Desktop), /mnt/c (WSL, podman machine),
// /mnt/host/c and /run/desktop/mnt/host/c (Docker Desktop WSL2),
// /host_mnt/c (Docker Desktop).
var driveAliasRe = regexp.MustCompile(`^/(?:mnt/(?:host/)?|host_mnt/|run/desktop/mnt/host/)?([A-Za-z])(/.*)?$`)

// uncDriveAliasRe matches the "//c/x" spelling of the /c drive alias.
var uncDriveAliasRe = regexp.MustCompile(`^//[A-Za-z](?:/|$)`)

// driveRelRe matches a drive-relative Windows path ("C:foo", "C::/dst"),
// which podman on Windows resolves against the current directory of that
// drive.
var driveRelRe = regexp.MustCompile(`^[A-Za-z]:(?:[^\\/:]|:)`)

// driveMountDirs are the POSIX directories that hold every host drive (or
// Docker Desktop's bind-mount staging of them) on a Windows daemon's engine.
var driveMountDirs = []string{"/mnt/host", "/host_mnt", "/run/desktop/mnt/host", "/mnt/wsl", "/mnt/wslg"}

// exposesDriveMounts reports whether the cleaned POSIX path p is, on a
// Windows daemon, one of the drive-mount dirs, a parent of one, or inside
// one without being a drive alias (drive aliases are checked first).
func exposesDriveMounts(p string) bool {
	for _, d := range driveMountDirs {
		if within(p, d) || within(d, p) {
			return true
		}
	}
	return false
}

// driveAlias maps a cleaned POSIX path that aliases a host drive on a
// Windows daemon to its normalized drive path ("/mnt/c/x" → "c:/x").
func driveAlias(cleaned string) (string, bool) {
	if hostOS != "windows" {
		return "", false
	}
	m := driveAliasRe.FindStringSubmatch(cleaned)
	if m == nil {
		return "", false
	}
	return normalizeDrivePath(m[1] + ":/" + strings.TrimPrefix(m[2], "/")), true
}

func isDrivePath(p string) bool { return driveRe.MatchString(p) }

// IsAbsVolumeRoot reports whether root is a usable allowed_volume_roots
// entry on any daemon OS: a POSIX absolute path ("/srv/x", matched in the
// container engine's namespace) or a Windows drive-letter absolute path
// ("C:\srv", "C:/srv").
func IsAbsVolumeRoot(root string) bool {
	if strings.HasPrefix(root, "//") {
		return false // UNC spelling; UNC sources are always denied
	}
	return strings.HasPrefix(root, "/") || isDrivePath(root)
}

// normalizeDrivePath maps a drive-letter path to a canonical lower-case,
// forward-slash, lexically cleaned form ("C:\srv\..\Windows" → "c:/windows").
// Windows paths are case-insensitive.
func normalizeDrivePath(p string) string {
	return strings.ToLower(p[:2] + path.Clean(strings.ReplaceAll(p[2:], `\`, "/")))
}

// resolvePOSIXSource takes a cleaned POSIX path (the engine's namespace on
// every OS) and, on a non-Windows daemon where it also names the host
// filesystem, resolves symlinks so a symlink pointing at /proc cannot dodge
// the sensitive-path checks. A path with no existing ancestor keeps its
// cleaned form; any other resolution failure is returned.
func resolvePOSIXSource(cleaned string) (string, error) {
	if hostOS == "windows" {
		return cleaned, nil
	}
	if link := danglingLink(cleaned); link != "" {
		return "", fmt.Errorf("%s is a symlink to a missing target, which the engine would create", link)
	}
	r, err := resolveExisting(filepath.FromSlash(cleaned))
	if errors.Is(err, fs.ErrNotExist) {
		return cleaned, nil
	}
	if err != nil {
		return "", err
	}
	if r = filepath.ToSlash(r); strings.HasPrefix(r, "/") {
		return path.Clean(r), nil
	}
	return cleaned, nil
}

// danglingLink returns the first existing component of the slash-form path
// p ("/a/b" or "c:/a/b") that is a link — symlink, or a Windows junction or
// other reparse point — whose target does not exist, or "".
func danglingLink(p string) string {
	cur, rest := "", p
	if isDrivePath(p) {
		cur, rest = p[:2], p[2:]
	}
	for _, seg := range strings.Split(strings.TrimPrefix(rest, "/"), "/") {
		cur += "/" + seg
		fi, err := lstat(filepath.FromSlash(cur))
		if err != nil {
			return ""
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			if _, err := stat(filepath.FromSlash(cur)); errors.Is(err, fs.ErrNotExist) {
				return cur
			}
		}
	}
	return ""
}

// lstat and stat are the filesystem probes danglingLink uses.
var (
	lstat = os.Lstat
	stat  = os.Stat
)

// resolveDriveSource resolves the normalized drive path of src on a Windows
// daemon. A path that resolves to something other than a drive path (a UNC
// or volume-GUID target), or fails to resolve for any reason but having no
// existing ancestor, yields a violation.
func resolveDriveSource(src, drive string) (string, string) {
	if hostOS != "windows" {
		return drive, ""
	}
	if link := danglingLink(drive); link != "" {
		return "", fmt.Sprintf("docker.volumes source %q passes through %s, a link to a missing target, which the engine would create", src, link)
	}
	r, err := resolveExisting(filepath.FromSlash(drive))
	if errors.Is(err, fs.ErrNotExist) {
		return drive, ""
	}
	if err != nil {
		return "", fmt.Sprintf("docker.volumes source %q could not be resolved: %v", src, err)
	}
	if !isDrivePath(r) {
		return "", fmt.Sprintf("docker.volumes source %q resolves to %q, outside a Windows drive path", src, r)
	}
	return normalizeDrivePath(r), ""
}

// within reports whether p equals root or lives inside root's subtree. Both
// must be cleaned, slash-separated paths.
func within(root, p string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/")
}

func withinFold(root, p string) bool {
	return within(strings.ToLower(root), strings.ToLower(p))
}
