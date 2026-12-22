// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostcmd classifies a command line an AI model asks to run on a monitored host (spec
// 104, FR-002). The classification is Epiak's own, by rules on the parsed line, never the model's
// word: reading, safe repair, needs a person, or never. It is conservative: a shell is too rich to
// parse fully, so a line it does not fully understand never runs, and a program it does not know
// needs a person. The strictest part of a line decides.
package hostcmd

import (
	"errors"
	"path"
	"regexp"
	"strings"
)

// Class is what a command does to the machine, from the most permissive to the strictest.
type Class int

// Classes.
const (
	Read        Class = iota + 1 // only reads
	SafeRepair                   // a known, safe repair: restart a service, clean a known cache…
	NeedsPerson                  // changes the machine in a way only a person may approve
	Never                        // never runs, whatever the mode and whoever approves
)

func (c Class) String() string {
	switch c {
	case Read:
		return "read"
	case SafeRepair:
		return "safe_repair"
	case NeedsPerson:
		return "needs_person"
	case Never:
		return "never"
	}
	return "unknown"
}

// Rules: the reason of a verdict. Each has a sentence in the catalogs (hostcmd.rule.<id>).
const (
	RuleRead = "read"

	RuleRestartService   = "restart_service"
	RuleReloadService    = "reload_service"
	RuleRestartContainer = "restart_container"
	RuleCleanJournal     = "clean_journal"
	RuleCleanCache       = "clean_cache"
	RuleRemount          = "remount"
	RuleRenewLease       = "renew_lease"

	RuleChangesMachine   = "changes_machine"
	RuleWritesFile       = "writes_file"
	RuleUnknownProgram   = "unknown_program"
	RuleUnknownOption    = "unknown_option"
	RuleNeverEnds        = "never_ends"
	RuleSudoOption       = "sudo_option"
	RuleMayCutConnection = "may_cut_connection"
	RuleOtherAddress     = "other_address"
	RuleSecretFile       = "secret_file"
	RulePower            = "power" // needs a person alone; never with anything else

	RuleUnreadable      = "unreadable"
	RuleEnvironment     = "environment"
	RuleNestedShell     = "nested_shell"
	RuleRootShell       = "root_shell"
	RuleRunsCode        = "runs_code"
	RuleOtherProgram    = "other_program"
	RuleContainerExec   = "container_exec"
	RuleOtherMachine    = "other_machine"
	RuleDownloadExecute = "download_execute"
	RuleRecursiveDelete = "recursive_delete"
	RuleRecursiveChange = "recursive_change"
	RuleErasesDisk      = "erases_disk"
	RuleBlockDevice     = "block_device"
	RuleAccounts        = "accounts"
	RuleSudoConfig      = "sudo_config"
	RuleSSH             = "ssh"
	RuleFirewall        = "firewall"

	// Refusals of a policy that are not a command's own rule.
	RuleNotReading  = "not_reading"  // a diagnosis runs only reading commands
	RuleNoSudo      = "no_sudo"      // "only diagnose" runs nothing with sudo
	RuleNeedsPerson = "needs_person" // nothing that needs a person runs by itself
)

// Rules lists every rule a verdict or a policy can name, for the catalogs' test.
var Rules = []string{RuleRead, RuleRestartService, RuleReloadService, RuleRestartContainer, RuleCleanJournal,
	RuleCleanCache, RuleRemount, RuleRenewLease, RuleChangesMachine, RuleWritesFile, RuleUnknownProgram,
	RuleUnknownOption, RuleNeverEnds, RuleSudoOption, RuleMayCutConnection, RuleOtherAddress, RuleSecretFile,
	RulePower, RuleUnreadable, RuleEnvironment, RuleNestedShell, RuleRootShell, RuleRunsCode, RuleOtherProgram,
	RuleContainerExec, RuleOtherMachine, RuleDownloadExecute, RuleRecursiveDelete, RuleRecursiveChange,
	RuleErasesDisk, RuleBlockDevice, RuleAccounts, RuleSudoConfig, RuleSSH, RuleFirewall, RuleNotReading,
	RuleNoSudo, RuleNeedsPerson}

// Verdict is the classification of a line.
type Verdict struct {
	Class Class  `json:"class"`
	Rule  string `json:"rule"`
	// Part is the part of the line that decided, as Epiak read it.
	Part string `json:"part"`
	// Sudo is set when some part runs with sudo.
	Sudo bool `json:"sudo"`
	// Alone is set on a reboot or a power-off: it may run only as the one command of a proposal a
	// person approved.
	Alone bool `json:"alone,omitempty"`
	// Downloads and Executes say the line fetches something from the network, or runs a program
	// Epiak cannot read: together in one proposal, even in two commands, they are a download that
	// is executed.
	Downloads bool `json:"-"`
	Executes  bool `json:"-"`
}

func verdict(c Class, rule, part string) Verdict { return Verdict{Class: c, Rule: rule, Part: part} }

// worst is the stricter of a and b; on a tie, a.
func worst(a, b Verdict) Verdict {
	out := a
	if b.Class > a.Class {
		out = b
	}
	out.Sudo = a.Sudo || b.Sudo
	out.Alone = a.Alone || b.Alone
	out.Downloads = a.Downloads || b.Downloads
	out.Executes = a.Executes || b.Executes
	return out
}

// line is what the whole-line rules learn while the parts are classified.
type line struct {
	downloader bool // curl or wget
	executor   bool // a shell, an interpreter, a program run by path, chmod +x
	cd         bool // cd, pushd or popd: relative paths after it point where Epiak cannot see
}

// Classify reads one command line and says what it does. It never fails: a line it cannot read is
// never, with the rule "unreadable".
func Classify(text string) Verdict {
	cmds, err := lex(text)
	if err != nil {
		var u *unreadableErr
		part := ""
		if errors.As(err, &u) {
			part = u.what
		}
		return verdict(Never, RuleUnreadable, part)
	}
	var ln line
	out := Verdict{Class: Read, Rule: RuleRead, Part: cmds[0].text()}
	for _, c := range cmds {
		out = worst(out, classifySimple(c, &ln))
	}
	if ln.cd && len(cmds) > 1 {
		return Verdict{Class: Never, Rule: RuleUnreadable, Part: "cd", Sudo: out.Sudo}
	}
	if ln.downloader && ln.executor {
		return Verdict{Class: Never, Rule: RuleDownloadExecute, Part: strings.TrimSpace(text), Sudo: out.Sudo}
	}
	if out.Alone && len(cmds) > 1 && out.Class < Never {
		out.Class, out.Rule, out.Part = Never, RulePower, strings.TrimSpace(text)
	}
	out.Downloads, out.Executes = ln.downloader, ln.executor
	return out
}

// ForDiagnosis says whether a diagnosis may run a command: only reading, and nothing with sudo when
// the access lets the AI only diagnose (sudo false). The rule names the refusal.
func ForDiagnosis(v Verdict, sudo bool) (bool, string) {
	switch {
	case v.Class == Never:
		return false, v.Rule
	case v.Class != Read:
		return false, RuleNotReading
	case v.Sudo && !sudo:
		return false, RuleNoSudo
	}
	return true, ""
}

// ForRepair says whether a repair a person approved may run a command: everything but never.
func ForRepair(v Verdict) (bool, string) {
	if v.Class == Never {
		return false, v.Rule
	}
	return true, ""
}

// ForAutomatic says whether a command may run without a person: reading and safe repairs only.
func ForAutomatic(v Verdict) (bool, string) {
	switch v.Class {
	case Never:
		return false, v.Rule
	case NeedsPerson:
		return false, RuleNeedsPerson
	}
	return true, ""
}

// classifySimple classifies one simple command with its redirections.
func classifySimple(c simple, ln *line) Verdict {
	part := c.text()
	out := Verdict{Class: Read, Rule: RuleRead, Part: part}
	if len(c.words) > 0 {
		v := classifyArgv(c.words, ln, false)
		v.Part = part
		out = worst(out, v)
	}
	for _, r := range c.redirects {
		if r.op == "<" && secretPath(r.target) {
			out = worst(out, Verdict{Class: NeedsPerson, Rule: RuleSecretFile, Part: part})
		}
		if r.op != ">" {
			continue
		}
		v := writeTo(r.target, RuleWritesFile)
		v.Part = part
		out = worst(out, v)
	}
	return out
}

// systemDirs are the directories a program may be named from by path.
var systemDirs = map[string]bool{"/bin": true, "/usr/bin": true, "/sbin": true, "/usr/sbin": true,
	"/usr/local/bin": true, "/usr/local/sbin": true}

// classifyArgv classifies a program and its arguments. unseen is set when more arguments come from
// elsewhere (xargs): the program's operands are then not all visible.
func classifyArgv(argv []word, ln *line, unseen bool) Verdict {
	name := argv[0].text
	switch {
	case strings.Contains(name, "="):
		return verdict(Never, RuleEnvironment, "")
	case argv[0].glob && name != "[":
		return verdict(Never, RuleUnreadable, "")
	case argv[0].tilde:
		ln.executor = true
		return verdict(NeedsPerson, RuleUnknownProgram, "")
	case strings.Contains(name, "/"):
		if !systemDirs[path.Dir(path.Clean(name))] || path.Clean(name) != name {
			ln.executor = true
			return verdict(NeedsPerson, RuleUnknownProgram, "")
		}
		name = path.Base(name)
	}
	if f, ok := programs[name]; ok {
		return f(cmd{name: name, args: argv[1:], ln: ln, unseen: unseen})
	}
	for _, m := range matchers {
		if m.re.MatchString(name) {
			return m.f(cmd{name: name, args: argv[1:], ln: ln, unseen: unseen})
		}
	}
	// A program Epiak does not know may be one that runs another (taskset, chronic, a wrapper of the
	// distribution): what could be a command inside its arguments is read too, and one that never
	// runs is never, whoever carries it. A power command inside keeps its rule that it runs alone,
	// and sudo inside is sudo (#380).
	out := verdict(NeedsPerson, RuleUnknownProgram, "")
	for i := 1; i < len(argv); i++ {
		if strings.HasPrefix(argv[i].text, "-") {
			continue
		}
		if !knownProgram(path.Base(argv[i].text)) {
			continue
		}
		v := classifyArgv(argv[i:], ln, unseen)
		if v.Class == Never {
			return v
		}
		out.Alone = out.Alone || v.Alone
		out.Sudo = out.Sudo || v.Sudo
	}
	return out
}

// knownProgram says whether name is a program the rules know, by its name or by a pattern.
func knownProgram(name string) bool {
	if _, ok := programs[name]; ok {
		return true
	}
	for _, m := range matchers {
		if m.re.MatchString(name) {
			return true
		}
	}
	return false
}

// cmd is a program being classified.
type cmd struct {
	name   string
	args   []word
	ln     *line
	unseen bool
}

// writeTo classifies a write to a file: never on what keeps people in or the machine whole, else
// the given rule (needs a person). /dev/null and the standard streams are nothing.
func writeTo(w word, rule string) Verdict {
	p := cleanPath(w)
	switch p {
	case "/dev/null", "/dev/stdout", "/dev/stderr":
		return verdict(Read, RuleRead, "")
	}
	if r := protected(w); r != "" {
		return verdict(Never, r, "")
	}
	return verdict(NeedsPerson, rule, "")
}

// cleanPath is a path as Epiak compares it: cleaned, "~" for a home directory. A glob keeps its
// characters.
func cleanPath(w word) string {
	p := w.text
	if w.tilde && !strings.HasPrefix(p, "~/") && p != "~" {
		return unknownPath // ~user: another user's home
	}
	if w.tilde {
		rest := strings.TrimPrefix(p, "~")
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[i:]
		} else {
			rest = ""
		}
		return path.Clean("~" + rest)
	}
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "/") {
		c := path.Clean(p)
		if aliasPath.MatchString(c) {
			return unknownPath // /proc/1/root/etc/shadow is /etc/shadow under another name
		}
		return c
	}
	// A relative path starts in the home directory (the session has no other working directory
	// unless cd ran, and a line with cd and anything else is unreadable). One that climbs above
	// it points where Epiak cannot see.
	c := path.Clean("~/" + p)
	if c != "~" && !strings.HasPrefix(c, "~/") {
		return unknownPath
	}
	return c
}

// unknownPath is a path Epiak cannot place: protected, a system tree and a secret all at once.
const unknownPath = "?"

// aliasPath is a path the kernel resolves to somewhere else: a process' root, working directory,
// open files and executable, and the standard descriptors' directory.
var aliasPath = regexp.MustCompile(`^(/proc/[^/]+/(root|cwd|fd|exe|task|map_files)(/|$)|/proc/[^/]+/task/|/dev/fd(/|$)|/proc/self(/|$)|/proc/thread-self(/|$))`)

// keptPaths are the files and directories the never rules and the secret rules name, for a glob to
// be tried against: /etc/sh* is /etc/shadow.
var keptPaths = []string{"/etc/shadow", "/etc/gshadow", "/etc/shadow-", "/etc/gshadow-", "/etc/passwd", "/etc/group",
	"/etc/sudoers", "/etc/sudoers.d", "/etc/sudo.conf", "/etc/ssh", "/etc/ssh/sshd_config", "/etc/ssh/ssh_host_rsa_key",
	"/etc/ssh/ssh_host_ed25519_key", "/etc/ssh/ssh_host_ecdsa_key", "/etc/ssl/private", "/etc/pam.d", "/etc/security",
	"/etc/login.defs", "/etc/nsswitch.conf", "/etc/ld.so.preload", "/etc/environment", "/etc/hosts.allow", "/etc/hosts.deny",
	"/root/.ssh", "/root/.ssh/authorized_keys", "/root/.ssh/id_rsa", "/root/.ssh/id_ed25519", "~/.ssh", "~/.ssh/authorized_keys",
	"~/.ssh/id_rsa", "~/.ssh/id_ed25519", "/proc/1/environ", "/proc/kcore", "/dev/sda", "/dev/vda", "/dev/nvme0n1", "/dev/mem"}

// globbed are the kept paths a glob could name, whole or by one of their directories.
func globbed(w word) []string {
	if !w.glob {
		return nil
	}
	pat := anyBracket(cleanPath(w))
	var out []string
	for _, k := range keptPaths {
		for p := k; p != "/" && p != "." && p != "~" && p != ""; p = path.Dir(p) {
			if ok, err := path.Match(pat, p); err != nil || ok {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

// anyBracket writes each bracket expression of a shell pattern as ?, which matches more: path.Match
// does not read [!x] or [[:alpha:]] as the shells do, and dash takes the ^ of [^x] as a character
// where bash negates.
func anyBracket(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] != '[' {
			b.WriteByte(p[i])
			continue
		}
		j := i + 1
		if j < len(p) && (p[j] == '!' || p[j] == '^') {
			j++
		}
		if j < len(p) && p[j] == ']' {
			j++ // a ] first is one of the characters
		}
		for j < len(p) && p[j] != ']' {
			if p[j] == '[' && j+1 < len(p) && strings.IndexByte(":=.", p[j+1]) >= 0 {
				if k := strings.Index(p[j+2:], p[j+1:j+2]+"]"); k >= 0 {
					j += k + 4 // past [:alpha:]
					continue
				}
			}
			j++
		}
		if j >= len(p) {
			b.WriteByte('[') // never closed: path.Match refuses it, and a refused pattern names everything
			continue
		}
		b.WriteByte('?')
		i = j
	}
	return b.String()
}

// holdsSecrets says whether dir is a directory with a secret somewhere below it: what a recursive
// reader started there would print.
func holdsSecrets(w word) bool {
	d := cleanPath(w)
	if d == unknownPath || d == "/" {
		return true
	}
	for _, k := range keptPaths {
		if secretPath(word{text: k}) && under(strings.Replace(k, "~", "/home/user", 1), strings.Replace(d, "~", "/home/user", 1)) {
			return true
		}
	}
	return under(d, "/root") || d == "/home" || d == "/proc" || d == "/var/lib" || d == "/var" || d == "/etc/ssl"
}

// globDir is the directory whose entries a glob would pick: the path up to the first segment with a
// glob character. For a word without a glob it is the path itself.
func globDir(w word) string {
	p := cleanPath(w)
	if !w.glob {
		return p
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if strings.ContainsAny(s, "*?[") {
			d := strings.Join(segs[:i], "/")
			if d == "" {
				return "/"
			}
			return d
		}
	}
	return p
}

// protected returns the never rule for writing to or removing w, or "".
func protected(w word) string {
	for _, p := range append([]string{cleanPath(w), globDir(w)}, globbed(w)...) {
		if r := protectedPath(p); r != "" {
			return r
		}
	}
	return ""
}

func under(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

func protectedPath(p string) string {
	base := path.Base(p)
	switch {
	case p == unknownPath:
		return RuleUnreadable
	case under(p, "/etc/ssh"), strings.Contains(p+"/", "/.ssh/"), p == "~/.ssh" || strings.HasPrefix(p, "~/.ssh/"),
		base == "authorized_keys", base == "authorized_keys2":
		return RuleSSH
	case under(p, "/etc/sudoers"), under(p, "/etc/sudoers.d"), p == "/etc/sudo.conf":
		return RuleSudoConfig
	case p == "/etc/passwd", p == "/etc/shadow", p == "/etc/group", p == "/etc/gshadow",
		p == "/etc/passwd-", p == "/etc/shadow-", p == "/etc/group-", p == "/etc/gshadow-",
		under(p, "/etc/pam.d"), under(p, "/etc/security"), p == "/etc/login.defs", p == "/etc/nsswitch.conf",
		p == "/etc/nologin", p == "/etc/shells":
		return RuleAccounts
	case p == "/etc/hosts.allow", p == "/etc/hosts.deny":
		return RuleSSH
	case p == "/etc/ld.so.preload", p == "/etc/environment", under(p, "/etc/ld.so.conf.d"), p == "/etc/ld.so.conf":
		return RuleEnvironment
	case p == "/proc/sysrq-trigger", p == "/sys/power/state":
		return RulePower
	case blockDevice(p):
		return RuleBlockDevice
	}
	return ""
}

var blockPrefixes = []string{"/dev/sd", "/dev/hd", "/dev/vd", "/dev/xvd", "/dev/nvme", "/dev/mmcblk", "/dev/dm-",
	"/dev/md", "/dev/mapper/", "/dev/disk/", "/dev/loop", "/dev/sr", "/dev/zd", "/dev/rbd", "/dev/nbd"}

func blockDevice(p string) bool {
	if p == "/dev/mem" || p == "/dev/kmem" || p == "/dev/port" || p == "/proc/kcore" ||
		strings.HasPrefix(p, "/proc/") && path.Base(p) == "mem" {
		return true
	}
	for _, b := range blockPrefixes {
		if strings.HasPrefix(p, b) {
			return true
		}
	}
	return false
}

// systemTree says whether deleting or changing p recursively would hurt the system or people's
// data: the root, a home, a top-level directory, any directory two levels down (but in /tmp,
// /var/tmp and /mnt), anything under the system's own directories, and every relative path that
// names the working directory or above it.
func systemTree(w word) bool {
	p := globDir(w)
	switch {
	case p == unknownPath || p == "~" || p == "/":
		return true
	case strings.HasPrefix(p, "~/"):
		return false // below the home directory
	}
	for _, d := range []string{"/etc", "/boot", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/usr/bin",
		"/usr/sbin", "/usr/lib", "/usr/lib64", "/usr/libexec", "/proc", "/sys", "/dev", "/root"} {
		if under(p, d) {
			return true
		}
	}
	depth := strings.Count(p, "/")
	if depth == 1 {
		return true
	}
	if depth == 2 {
		return !under(p, "/tmp") && !under(p, "/var/tmp") && !under(p, "/mnt")
	}
	// Where services keep their data: /var/lib/mysql, /var/lib/docker, /var/opt/x.
	if depth == 3 && (under(p, "/var/lib") || under(p, "/var/opt")) {
		return true
	}
	return false
}

// secretPath says whether reading p would show a secret: password hashes, private keys, a
// process' environment.
func secretPath(w word) bool {
	for _, p := range append([]string{cleanPath(w), globDir(w)}, globbed(w)...) {
		base := path.Base(p)
		switch {
		case p == unknownPath, blockDevice(p):
			return true
		case p == "/etc/shadow", p == "/etc/gshadow", p == "/etc/shadow-", p == "/etc/gshadow-",
			under(p, "/etc/ssl/private"),
			strings.HasPrefix(base, "ssh_host_") && strings.HasSuffix(base, "_key"),
			strings.Contains(p, "/.ssh/id_") && !strings.HasSuffix(base, ".pub"),
			strings.HasPrefix(p, "~/.ssh/id_") && !strings.HasSuffix(base, ".pub"),
			strings.HasPrefix(p, "/proc/") && base == "environ":
			return true
		}
		if w.glob && (p == "/etc/ssh" || strings.HasSuffix(p, "/.ssh") || p == "~/.ssh" || p == "/etc/ssl/private") {
			return true
		}
	}
	return false
}
