// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hostcmd

import (
	"net"
	"net/url"
	"path"
	"regexp"
	"strings"
)

func read() Verdict              { return verdict(Read, RuleRead, "") }
func safe(rule string) Verdict   { return verdict(SafeRepair, rule, "") }
func person(rule string) Verdict { return verdict(NeedsPerson, rule, "") }
func never(rule string) Verdict  { return verdict(Never, rule, "") }

// options is a command's arguments split by an option table.
type options struct {
	flags    []flag
	operands []word
	bad      string // the first option the table does not know
}

type flag struct {
	name  string // "-x" or "--name"
	value string
}

func (o options) has(names ...string) bool {
	for _, f := range o.flags {
		for _, n := range names {
			if f.name == n {
				return true
			}
		}
	}
	return false
}

func (o options) value(names ...string) (string, bool) {
	for _, f := range o.flags {
		for _, n := range names {
			if f.name == n {
				return f.value, true
			}
		}
	}
	return "", false
}

// optSpec describes a program's options.
type optSpec struct {
	short    string          // short options without a value
	shortVal string          // short options that take one
	long     map[string]bool // long options; true when they take a value
	// numeric accepts -N (only digits) as an option, as head -5 or kill -9 have.
	numeric bool
}

// parse splits args by s. An option the table does not know sets bad and stops the parse: the
// command then needs a person (or is refused in a diagnosis).
func parse(args []word, s optSpec) options {
	var o options
	for i := 0; i < len(args); i++ {
		a := args[i].text
		switch {
		case a == "--":
			o.operands = append(o.operands, args[i+1:]...)
			return o
		case strings.HasPrefix(a, "--"):
			name, val, eq := strings.Cut(a, "=")
			takes, ok := s.long[name]
			if !ok || eq && !takes {
				o.bad = a
				return o
			}
			if takes && !eq {
				if i+1 >= len(args) {
					o.bad = a
					return o
				}
				i++
				val = args[i].text
			}
			o.flags = append(o.flags, flag{name: name, value: val})
		case len(a) > 1 && a[0] == '-':
			if s.numeric && strings.Trim(a[1:], "0123456789") == "" {
				o.flags = append(o.flags, flag{name: a})
				continue
			}
			for j := 1; j < len(a); j++ {
				c := a[j]
				switch {
				case strings.IndexByte(s.short, c) >= 0:
					o.flags = append(o.flags, flag{name: "-" + string(c)})
				case strings.IndexByte(s.shortVal, c) >= 0:
					val := a[j+1:]
					if val == "" {
						if i+1 >= len(args) {
							o.bad = a
							return o
						}
						i++
						val = args[i].text
					}
					o.flags = append(o.flags, flag{name: "-" + string(c), value: val})
					j = len(a)
				default:
					o.bad = a
					return o
				}
			}
		default:
			o.operands = append(o.operands, args[i])
		}
	}
	return o
}

func longs(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		if v, ok := strings.CutSuffix(n, "="); ok {
			m[v] = true
		} else {
			m[n] = false
		}
	}
	return m
}

// secretArgs says whether an argument names a file whose reading shows a secret.
func secretArgs(args []word) bool {
	for _, a := range args {
		if secretPath(a) {
			return true
		}
		if _, after, ok := strings.Cut(a.text, "="); ok && secretPath(word{text: after, glob: a.glob}) {
			return true
		}
	}
	return false
}

// reader is a program that cannot write a file or run another by any option: it reads whatever
// its options say, unless one of its arguments is a secret.
func reader(c cmd) Verdict {
	if secretArgs(c.args) {
		return person(RuleSecretFile)
	}
	// Files named by another command's output (xargs) are files Epiak cannot see.
	if c.unseen && readsFiles[c.name] {
		return person(RuleSecretFile)
	}
	// A reader that walks a directory prints what is below it. A relative path is below the home
	// directory, where the user's own keys are (#365).
	if recursive[c.name] {
		if paths, walks := walked(c); walks {
			for _, p := range paths {
				if holdsSecrets(p) {
					return person(RuleSecretFile)
				}
			}
		}
	}
	return read()
}

// grepValued and diffValued are the short options of grep and diff that take a value;
// grepLongValued and diffLongValued their long ones, when written with the value apart
// ("--include '*.conf'"). An option they do not know only makes more words count as paths.
const (
	grepValued = "efmABCdD"
	diffValued = "CDFILSUWxX"
)

var grepLongValued = map[string]bool{"--regexp": true, "--file": true, "--max-count": true, "--after-context": true,
	"--before-context": true, "--context": true, "--include": true, "--exclude": true, "--exclude-dir": true,
	"--exclude-from": true, "--label": true, "--binary-files": true, "--devices": true, "--directories": true}

var diffLongValued = map[string]bool{"--ifdef": true, "--show-function-line": true, "--ignore-matching-lines": true,
	"--label": true, "--starting-file": true, "--width": true, "--tabsize": true, "--exclude": true,
	"--exclude-from": true, "--horizon-lines": true, "--line-format": true, "--old-line-format": true,
	"--new-line-format": true, "--unchanged-line-format": true, "--old-group-format": true,
	"--new-group-format": true, "--unchanged-group-format": true, "--changed-group-format": true}

// walked returns the directories a recursive reader walks, and whether it walks at all: diff's
// operands (and its --from-file and --to-file); grep's operands but its pattern, or the working
// directory when none is named. grep also walks with -d recurse, and getopt takes the beginning of a
// long option for the whole of it (--rec is --recursive).
func walked(c cmd) ([]word, bool) {
	short, long := grepValued, grepLongValued
	if c.name == "diff" {
		short, long = diffValued, diffLongValued
	}
	recurse := func(v string) bool { return strings.HasPrefix(v, "rec") } // grep reads "rec" as "recurse"
	walks, pattern := false, false
	var operands []word
	for i := 0; i < len(c.args); i++ {
		t := c.args[i].text
		next := func() string {
			if i+1 < len(c.args) {
				return c.args[i+1].text
			}
			return ""
		}
		switch {
		case t == "--":
			operands = append(operands, c.args[i+1:]...)
			i = len(c.args)
		case strings.HasPrefix(t, "--"):
			name, val, eq := strings.Cut(t, "=")
			if len(name) > 3 && (strings.HasPrefix("--recursive", name) || strings.HasPrefix("--dereference-recursive", name)) {
				walks = true
			}
			if c.name != "diff" && len(name) > 3 && strings.HasPrefix("--directories", name) {
				if !eq {
					val = next()
				}
				walks = walks || recurse(val)
			}
			pattern = pattern || name == "--regexp" || name == "--file"
			if c.name == "diff" && (name == "--from-file" || name == "--to-file") {
				if !eq {
					val = next()
					i++
				}
				operands = append(operands, word{text: val})
				continue
			}
			if !eq && long[name] {
				i++ // its value
			}
		case len(t) > 1 && t[0] == '-':
			for j := 1; j < len(t); j++ {
				switch {
				case t[j] == 'r' || t[j] == 'R':
					walks = true
				case strings.IndexByte(short, t[j]) >= 0:
					val := t[j+1:]
					if val == "" {
						val = next()
						i++ // the value is the next word
					}
					if c.name != "diff" {
						pattern = pattern || t[j] == 'e' || t[j] == 'f'
						walks = walks || t[j] == 'd' && recurse(val)
					}
					j = len(t)
				}
			}
		default:
			operands = append(operands, c.args[i])
		}
	}
	if c.name == "diff" {
		return operands, walks
	}
	if !pattern && len(operands) > 0 {
		operands = operands[1:]
	}
	if len(operands) == 0 {
		operands = []word{{text: "."}}
	}
	return operands, walks
}

// readsFiles are the readers whose operands are files they print (dig with -f, tree with
// --fromfile); recursive, those that walk a directory when asked.
var (
	readsFiles = map[string]bool{"dig": true, "tree": true, "cat": true, "head": true, "tail": true, "tac": true, "nl": true, "od": true, "hexdump": true,
		"strings": true, "base64": true, "base32": true, "xxd": true, "grep": true, "egrep": true, "fgrep": true, "zgrep": true,
		"zegrep": true, "zfgrep": true, "zcat": true, "bzcat": true, "xzcat": true, "zstdcat": true, "cut": true, "sort": true,
		"uniq": true, "rev": true, "fold": true, "column": true, "jq": true, "diff": true, "cmp": true, "comm": true, "sed": true,
		"awk": true, "gawk": true, "mawk": true, "nawk": true}
	recursive = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "zgrep": true, "diff": true}
)

// readerWithout is a reader unless one of the given options (short letters or long names) is used,
// which makes it the given verdict.
func readerWithout(short string, longNames []string, v Verdict) func(cmd) Verdict {
	return func(c cmd) Verdict {
		if longOption(c.args, longNames...) {
			return v
		}
		for _, a := range c.args {
			t := a.text
			if t == "--" {
				break
			}
			if len(t) > 1 && t[0] == '-' && t[1] != '-' && strings.ContainsAny(t[1:], short) && short != "" {
				return v
			}
		}
		return reader(c)
	}
}

// longOption says whether args use one of the long options names before a --. getopt takes the
// beginning of a long option for the whole of it: --outp is --output (#700).
func longOption(args []word, names ...string) bool {
	for _, a := range args {
		if a.text == "--" {
			return false
		}
		name, _, _ := strings.Cut(a.text, "=")
		if len(name) <= 2 || !strings.HasPrefix(name, "--") {
			continue
		}
		for _, n := range names {
			if strings.HasPrefix(n, name) {
				return true
			}
		}
	}
	return false
}

var programs map[string]func(cmd) Verdict

// matcher classifies the programs whose names match re (versioned names: python3.12, mkfs.ext4…).
type matcher struct {
	re *regexp.Regexp
	f  func(cmd) Verdict
}

var matchers []matcher

func match(re string, f func(cmd) Verdict) {
	matchers = append(matchers, matcher{regexp.MustCompile(re), f})
}

func init() {
	programs = map[string]func(cmd) Verdict{}
	for _, n := range strings.Fields(`cat head wc stat ls du df cut tr nl column rev fold tac comm cmp diff md5sum
		sha1sum sha224sum sha256sum sha384sum sha512sum b2sum cksum base64 base32 od hexdump strings jq
		grep egrep fgrep zgrep zegrep zfgrep dig nslookup host traceroute tracepath readlink
		realpath basename dirname which whereis seq expr numfmt getfacl lsattr pgrep pidof netstat uptime uname
		id whoami groups w who last lastlog lscpu lspci lsusb lsmod modinfo nproc arch getconf locale printenv tty
		users lsblk echo printf true false test [ sleep pwd : type dpkg-query lsns lsipc lslocks`) {
		programs[n] = reader
	}
	// bash's printf -v sets a variable, PATH for one, under what the rest of the line runs; dash's
	// printf has no -v.
	programs["printf"] = func(c cmd) Verdict {
		if len(c.args) > 0 && strings.HasPrefix(c.args[0].text, "-v") {
			return never(RuleEnvironment)
		}
		return reader(c)
	}
	for _, n := range []string{"cd", "pushd", "popd"} {
		programs[n] = func(c cmd) Verdict { c.ln.cd = true; return read() }
	}
	programs["tail"] = readerWithout("fF", []string{"--follow", "--retry"}, person(RuleNeverEnds))
	programs["file"] = readerWithout("C", []string{"--compile"}, person(RuleWritesFile))
	programs["ss"] = readerWithout("KD", []string{"--kill", "--diag"}, person(RuleChangesMachine))
	programs["lsof"] = func(c cmd) Verdict {
		for _, a := range c.args {
			if strings.HasPrefix(a.text, "+r") { // lsof's repeat mode is -r and +r
				return person(RuleNeverEnds)
			}
		}
		return readerWithout("r", nil, person(RuleNeverEnds))(c)
	}
	programs["findmnt"] = readerWithout("p", []string{"--poll"}, person(RuleNeverEnds))
	// tree -R runs tree again in each directory at the depth limit and writes a 00Tree.html there.
	programs["tree"] = readerWithout("oR", nil, person(RuleWritesFile))
	// dig -f reads its queries from a file, and sends each line of it to a name server: a file
	// glued to the option is no operand the secret rule sees.
	programs["dig"] = func(c cmd) Verdict {
		for _, a := range c.args {
			if strings.HasPrefix(a.text, "-f") {
				return person(RuleSecretFile)
			}
		}
		return reader(c)
	}
	sortWrites := readerWithout("o", []string{"--output", "--compress-program"}, person(RuleWritesFile))
	programs["sort"] = func(c cmd) Verdict {
		// --files0-from prints the files named in a file, or in its input with -: files Epiak
		// cannot see. du and wc take it too, but print only sizes and counts.
		if longOption(c.args, "--files0-from") {
			return person(RuleSecretFile)
		}
		return sortWrites(c)
	}
	programs["dmesg"] = dmesg
	programs["uniq"] = atMostOperands(1)
	programs["xxd"] = atMostOperands(1)
	// zstdcat -o writes a file, and passes through what is not compressed: operands only.
	for _, n := range []string{"zcat", "bzcat", "xzcat", "zstdcat"} {
		programs[n] = noOptions
	}
	programs["ps"] = ps
	programs["getent"] = getent
	match(`^ip6?tables(-legacy|-nft)?-save$`, tablesSave)
	programs["free"] = readerWithout("s", []string{"--seconds"}, person(RuleNeverEnds))
	for _, n := range []string{"vmstat", "iostat", "mpstat", "pidstat"} {
		programs[n] = sampler
	}
	programs["top"] = top
	programs["mtr"] = mtr
	programs["ping"] = ping
	programs["ping6"] = ping
	programs["date"] = date
	programs["hostname"] = hostname
	programs["env"] = func(c cmd) Verdict {
		if len(c.args) == 0 {
			return read()
		}
		return never(RuleEnvironment)
	}
	programs["command"] = func(c cmd) Verdict {
		if len(c.args) > 0 && (c.args[0].text == "-v" || c.args[0].text == "-V") {
			return read()
		}
		return never(RuleOtherProgram)
	}
	programs["crontab"] = func(c cmd) Verdict {
		if len(c.args) == 1 && c.args[0].text == "-l" {
			return read()
		}
		return person(RuleChangesMachine)
	}
	programs["sysctl"] = sysctl
	programs["mount"] = mount
	programs["umount"] = func(cmd) Verdict { return person(RuleChangesMachine) }

	// Wrappers Epiak reads through.
	programs["sudo"] = sudo
	programs["timeout"] = timeout
	programs["nice"] = nice
	programs["nohup"] = func(c cmd) Verdict { return inner(c, c.args) }
	programs["ionice"] = ionice
	// time is bash's reserved word, with -p only; dash runs /usr/bin/time, whose -o writes a file.
	programs["time"] = func(c cmd) Verdict {
		args := c.args
		if len(args) > 0 && args[0].text == "-p" {
			args = args[1:]
		}
		if len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
			return never(RuleUnreadable)
		}
		return inner(c, args)
	}
	programs["xargs"] = xargs
	programs["find"] = find
	programs["sed"] = sed
	for _, n := range []string{"awk", "gawk", "mawk", "nawk"} {
		programs[n] = awk
	}

	// Shells and programs that run what Epiak cannot read.
	for _, n := range strings.Fields("sh bash dash zsh ksh mksh fish csh tcsh ash rbash eval exec source . trap fc") {
		programs[n] = func(c cmd) Verdict { c.ln.executor = true; return never(RuleNestedShell) }
	}
	// The shell's own words: what follows them is a command Epiak would read as their argument.
	for _, n := range strings.Fields("if then else elif fi for while until do done case esac in function select coproc ! [[ ]] return break continue wait") {
		programs[n] = func(cmd) Verdict { return never(RuleUnreadable) }
	}
	for _, n := range strings.Fields("export unset alias unalias set declare typeset readonly local shopt hash enable ulimit let mapfile readarray") {
		programs[n] = func(cmd) Verdict { return never(RuleEnvironment) }
	}
	for _, n := range strings.Fields("su runuser") {
		programs[n] = func(cmd) Verdict { return never(RuleRootShell) }
	}
	for _, n := range strings.Fields(`doas pkexec sg newgrp chroot nsenter unshare watch flock script strace ltrace gdb
		valgrind busybox toybox at batch systemd-run run-parts parallel expect screen tmux builtin stdbuf setsid
		start-stop-daemon systemd-nspawn machinectl capsh setpriv firejail dbus-run-session nc ncat netcat socat
		telnet xdg-open`) {
		programs[n] = func(c cmd) Verdict { c.ln.executor = true; return never(RuleOtherProgram) }
	}
	for _, n := range strings.Fields("ssh scp sftp ssh-copy-id") {
		programs[n] = func(cmd) Verdict { return never(RuleOtherMachine) }
	}
	programs["rsync"] = func(c cmd) Verdict {
		for _, a := range c.args {
			if !strings.HasPrefix(a.text, "-") && strings.Contains(a.text, ":") {
				return never(RuleOtherMachine)
			}
		}
		return writer(c, false)
	}
	programs["ssh-keygen"] = func(c cmd) Verdict {
		o := parse(c.args, optSpec{short: "lvE", shortVal: "f"})
		if o.bad == "" && o.has("-l") && len(o.operands) == 0 {
			return reader(c)
		}
		return never(RuleSSH)
	}
	programs["ssh-keyscan"] = func(cmd) Verdict { return person(RuleOtherAddress) }
	programs["sshd"] = func(c cmd) Verdict {
		if len(c.args) == 1 && (c.args[0].text == "-t" || c.args[0].text == "-T") {
			return read()
		}
		return never(RuleSSH)
	}
	codeRunner := func(c cmd) Verdict {
		if len(c.args) == 1 {
			switch c.args[0].text {
			case "--version", "-V", "-v", "--help":
				return read()
			}
		}
		c.ln.executor = true
		return never(RuleRunsCode)
	}
	match(`^(python[0-9.]*|perl[0-9.]*|ruby[0-9.]*|php[0-9.]*|node|nodejs|lua[0-9.]*|luajit|tclsh[0-9.]*|Rscript|deno|bun|java|jshell|irb|osascript|pwsh)$`, codeRunner)

	// Services, containers, the journal.
	programs["systemctl"] = systemctl
	programs["service"] = service
	programs["journalctl"] = journalctl
	programs["docker"] = docker
	programs["podman"] = docker
	programs["nginx"] = nginx
	programs["apachectl"] = apachectl
	programs["apache2ctl"] = apachectl
	programs["networkctl"] = networkctl
	programs["systemd-analyze"] = subcommands(map[string]Verdict{"blame": read(), "time": read(), "critical-chain": read()}, true)
	programs["timedatectl"] = subcommands(map[string]Verdict{"status": read(), "show": read(), "list-timezones": read(), "timesync-status": read()}, true)
	programs["hostnamectl"] = subcommands(map[string]Verdict{"status": read()}, true)
	programs["loginctl"] = subcommands(map[string]Verdict{"list-sessions": read(), "list-users": read(), "list-seats": read(),
		"show-session": read(), "show-user": read(), "session-status": read(), "user-status": read()}, true)
	programs["resolvectl"] = subcommands(map[string]Verdict{"status": read(), "query": read(), "statistics": read()}, true)
	programs["smartctl"] = smartctl

	// Packages.
	programs["apt-get"] = packages(map[string]Verdict{"clean": safe(RuleCleanCache), "autoclean": safe(RuleCleanCache), "check": read()})
	programs["apt"] = packages(map[string]Verdict{"clean": safe(RuleCleanCache), "autoclean": safe(RuleCleanCache),
		"list": read(), "show": read(), "policy": read(), "search": read()})
	programs["apt-cache"] = packages(map[string]Verdict{"policy": read(), "show": read(), "search": read(), "depends": read(),
		"rdepends": read(), "madison": read(), "showpkg": read()})
	programs["dnf"] = packages(map[string]Verdict{"clean": safe(RuleCleanCache), "list": read(), "info": read(), "repolist": read()})
	programs["yum"] = programs["dnf"]
	programs["dpkg"] = dpkg
	programs["rpm"] = rpm
	programs["snap"] = subcommands(map[string]Verdict{"list": read(), "info": read(), "services": read()}, false)

	// Writing files.
	for _, n := range []string{"rm", "unlink", "rmdir"} {
		programs[n] = rm
	}
	programs["shred"] = func(cmd) Verdict { return never(RuleErasesDisk) }
	for _, n := range []string{"mv", "touch", "truncate", "mkdir", "tee", "ln"} {
		programs[n] = func(c cmd) Verdict { return writer(c, true) }
	}
	for _, n := range []string{"cp", "install"} {
		programs[n] = func(c cmd) Verdict { return writer(c, false) }
	}
	for _, n := range []string{"chmod", "chown", "chgrp", "setfacl", "chattr"} {
		programs[n] = chmod
	}
	programs["dd"] = dd
	programs["curl"] = curl
	programs["wget"] = func(c cmd) Verdict {
		c.ln.downloader = true
		return person(RuleChangesMachine)
	}
	programs["kill"] = kill
	for _, n := range []string{"pkill", "killall"} {
		programs[n] = pkill
	}
	programs["killall5"] = func(cmd) Verdict { return never(RulePower) }

	// Disks and file systems.
	for _, n := range strings.Fields("mke2fs mkswap wipefs blkdiscard gdisk cgdisk cfdisk sgdisk lvremove vgremove pvremove lvreduce mkdosfs mkntfs") {
		programs[n] = func(cmd) Verdict { return never(RuleErasesDisk) }
	}
	match(`^mkfs(\..+)?$`, func(cmd) Verdict { return never(RuleErasesDisk) })
	programs["fdisk"] = listOnly("-l", never(RuleErasesDisk))
	programs["sfdisk"] = listOnly("-l", never(RuleErasesDisk))
	programs["parted"] = func(c cmd) Verdict {
		if len(c.args) == 1 && (c.args[0].text == "-l" || c.args[0].text == "--list") ||
			len(c.args) == 2 && c.args[1].text == "print" {
			return read()
		}
		return never(RuleErasesDisk)
	}
	programs["zpool"] = subcommands(map[string]Verdict{"status": read(), "list": read(), "iostat": read(),
		"destroy": never(RuleErasesDisk), "labelclear": never(RuleErasesDisk)}, false)
	programs["zfs"] = subcommands(map[string]Verdict{"list": read(), "get": read(), "destroy": never(RuleErasesDisk)}, false)
	programs["cryptsetup"] = subcommands(map[string]Verdict{"status": read(), "luksDump": read(),
		"luksFormat": never(RuleErasesDisk), "erase": never(RuleErasesDisk), "luksErase": never(RuleErasesDisk)}, false)
	programs["mdadm"] = func(c cmd) Verdict {
		for _, a := range c.args {
			switch a.text {
			case "--zero-superblock", "--create", "-C":
				return never(RuleErasesDisk)
			}
		}
		if len(c.args) > 0 {
			switch c.args[0].text {
			case "--detail", "-D", "--examine", "-E", "--query", "-Q":
				return read()
			}
		}
		return person(RuleChangesMachine)
	}
	nvme := subcommands(map[string]Verdict{"list": read(), "smart-log": read(), "id-ctrl": read(),
		"format": never(RuleErasesDisk), "sanitize": never(RuleErasesDisk)}, false)
	programs["nvme"] = func(c cmd) Verdict {
		// smart-log and id-ctrl read a disk's health and identity from its device, as smartctl does,
		// which the secret rule of a reader would refuse.
		if len(c.args) == 2 && (c.args[0].text == "smart-log" || c.args[0].text == "id-ctrl") && blockDevice(cleanPath(c.args[1])) {
			return read()
		}
		return nvme(c)
	}
	programs["hdparm"] = func(c cmd) Verdict {
		for _, a := range c.args {
			if strings.HasPrefix(a.text, "--security") || strings.HasPrefix(a.text, "--trim") || strings.HasPrefix(a.text, "--write") ||
				strings.HasPrefix(a.text, "--dco") {
				return never(RuleErasesDisk)
			}
		}
		return person(RuleChangesMachine)
	}

	// Accounts and sudo.
	for _, n := range strings.Fields(`useradd userdel usermod adduser deluser addgroup delgroup groupadd groupdel groupmod
		passwd chpasswd gpasswd newusers vipw vigr chsh chfn pwconv pwunconv grpconv grpunconv`) {
		programs[n] = func(cmd) Verdict { return never(RuleAccounts) }
	}
	programs["chage"] = listOnly("-l", never(RuleAccounts))
	for _, n := range []string{"visudo", "sudoedit"} {
		programs[n] = func(cmd) Verdict { return never(RuleSudoConfig) }
	}

	// The firewall.
	for _, n := range []string{"iptables", "ip6tables"} {
		programs[n] = iptables
	}
	match(`^ip6?tables(-legacy|-nft)?-restore$`, func(cmd) Verdict { return never(RuleFirewall) })
	match(`^ip6?tables-(legacy|nft)$`, iptables)
	programs["nft"] = nft
	programs["ufw"] = ufw
	programs["firewall-cmd"] = firewallCmd

	// The network.
	programs["ip"] = ip
	programs["ifconfig"] = func(c cmd) Verdict {
		if len(c.args) == 0 || len(c.args) == 1 {
			return read()
		}
		return person(RuleMayCutConnection)
	}
	for _, n := range []string{"ifdown", "ifup", "dhclient", "nmcli", "netplan"} {
		programs[n] = func(cmd) Verdict { return person(RuleMayCutConnection) }
	}
	programs["route"] = listOnly("-n", person(RuleChangesMachine))
	programs["arp"] = listOnly("-n", person(RuleChangesMachine))

	// Power.
	for _, n := range []string{"reboot", "poweroff", "halt", "shutdown", "kexec"} {
		programs[n] = func(cmd) Verdict { v := person(RulePower); v.Alone = true; return v }
	}
	for _, n := range []string{"init", "telinit"} {
		programs[n] = func(c cmd) Verdict {
			if len(c.args) == 1 && strings.Contains("0156sS", c.args[0].text) && len(c.args[0].text) == 1 {
				v := person(RulePower)
				v.Alone = true
				return v
			}
			return person(RuleChangesMachine)
		}
	}
}

// inner classifies the command a wrapper runs.
func inner(c cmd, argv []word) Verdict {
	if len(argv) == 0 {
		return read()
	}
	return classifyArgv(argv, c.ln, c.unseen)
}

func atMostOperands(n int) func(cmd) Verdict {
	return func(c cmd) Verdict {
		k := 0
		for _, a := range c.args {
			if !strings.HasPrefix(a.text, "-") || a.text == "-" {
				k++
			}
		}
		if k > n {
			return person(RuleWritesFile)
		}
		return reader(c)
	}
}

// listOnly reads when the only argument is the listing option (and perhaps a device), else v.
func listOnly(opt string, v Verdict) func(cmd) Verdict {
	return func(c cmd) Verdict {
		if len(c.args) >= 1 && len(c.args) <= 2 && c.args[0].text == opt {
			return read()
		}
		return v
	}
}

// subcommands reads the first operand as a subcommand, classified by the table; options are accepted
// only when anyOptions is set. A subcommand not in the table needs a person. No subcommand at all
// is the program's status (a read) when options are accepted.
func subcommands(table map[string]Verdict, anyOptions bool) func(cmd) Verdict {
	return func(c cmd) Verdict {
		for _, a := range c.args {
			if t := a.text; t == "-H" || t == "-M" || strings.HasPrefix(t, "--host") || strings.HasPrefix(t, "--machine") {
				return never(RuleOtherMachine)
			}
		}
		if longOption(c.args, "--host", "--machine") { // --ho=web2 is --host=web2
			return never(RuleOtherMachine)
		}
		for _, a := range c.args {
			if strings.HasPrefix(a.text, "-") {
				if !anyOptions {
					return person(RuleUnknownOption)
				}
				continue
			}
			if v, ok := table[a.text]; ok {
				if v.Class == Read && secretArgs(c.args) {
					return person(RuleSecretFile)
				}
				return v
			}
			return person(RuleChangesMachine)
		}
		if anyOptions {
			return read()
		}
		return person(RuleUnknownOption)
	}
}

var numberRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// sampler: vmstat and its kin repeat forever with a delay and no count.
func sampler(c cmd) Verdict {
	n := 0
	for _, a := range c.args {
		if numberRe.MatchString(a.text) {
			n++
		}
		if a.text == "-o" {
			return person(RuleWritesFile)
		}
	}
	if n == 1 {
		return person(RuleNeverEnds)
	}
	return reader(c)
}

func top(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "bcHiSs", shortVal: "nduopw"})
	if o.bad != "" {
		return person(RuleUnknownOption)
	}
	if _, ok := o.value("-n"); ok && o.has("-b") {
		return read()
	}
	return person(RuleNeverEnds)
}

func mtr(c cmd) Verdict {
	for _, a := range c.args {
		if a.text == "-r" || a.text == "--report" || a.text == "-rw" || a.text == "--report-wide" {
			return read()
		}
	}
	return person(RuleNeverEnds)
}

func ping(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "qn46DOv", shortVal: "cWwisI"})
	if o.bad != "" {
		return person(RuleUnknownOption)
	}
	count, ok := o.value("-c")
	if !ok && !o.has("-w") {
		return person(RuleNeverEnds)
	}
	if ok && (!numberRe.MatchString(count) || len(count) > 2) {
		return person(RuleNeverEnds)
	}
	if i, ok := o.value("-i"); ok && (!numberRe.MatchString(i) || strings.HasPrefix(i, "0")) {
		return person(RuleUnknownOption)
	}
	return read()
}

func date(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "uRI", shortVal: "dr", long: longs("--utc", "--rfc-2822", "--rfc-email", "--iso-8601",
		"--date=", "--reference=", "--rfc-3339=", "--universal")})
	if o.bad != "" {
		if strings.HasPrefix(o.bad, "-I") || strings.HasPrefix(o.bad, "--iso-8601=") {
			return read()
		}
		return person(RuleChangesMachine)
	}
	for _, op := range o.operands {
		if !strings.HasPrefix(op.text, "+") {
			return person(RuleChangesMachine)
		}
	}
	return read()
}

func hostname(c cmd) Verdict {
	for _, a := range c.args {
		switch a.text {
		case "-f", "--fqdn", "-i", "--ip-address", "-I", "--all-ip-addresses", "-s", "--short", "-d", "--domain",
			"-A", "--all-fqdns", "-a", "--alias":
		default:
			return person(RuleChangesMachine)
		}
	}
	return read()
}

func dmesg(c cmd) Verdict {
	for _, a := range c.args {
		t := a.text
		switch {
		case t == "-w" || t == "-W" || t == "--follow" || t == "--follow-new":
			return person(RuleNeverEnds)
		case strings.HasPrefix(t, "--clear") || strings.HasPrefix(t, "--console") || t == "--read-clear":
			return person(RuleChangesMachine)
		case len(t) > 1 && t[0] == '-' && t[1] != '-' && strings.ContainsAny(t[1:], "cCDEn"):
			return person(RuleChangesMachine)
		}
	}
	return read()
}

func sysctl(c cmd) Verdict {
	for _, a := range c.args {
		t := a.text
		if strings.Contains(t, "=") {
			return person(RuleChangesMachine)
		}
		if strings.HasPrefix(t, "-") {
			switch t {
			case "-a", "-A", "-n", "-N", "-e", "-b", "-q", "--all", "--values", "--names", "--ignore", "--binary", "--quiet":
			default: // -w, -p, -f, --load, --system and whatever else writes
				return person(RuleChangesMachine)
			}
		}
	}
	return read()
}

func mount(c cmd) Verdict {
	if len(c.args) == 0 || len(c.args) == 1 && c.args[0].text == "-l" {
		return read()
	}
	o := parse(c.args, optSpec{shortVal: "o"})
	if o.bad == "" && len(o.flags) == 1 && len(o.operands) == 1 {
		opts, _ := o.value("-o")
		// Only back to writable is a repair: remount,ro on / stops what runs on the machine.
		if (opts == "remount" || opts == "remount,rw" || opts == "rw,remount") && strings.HasPrefix(o.operands[0].text, "/") &&
			!o.operands[0].glob && !blockDevice(cleanPath(o.operands[0])) {
			return safe(RuleRemount)
		}
	}
	return person(RuleChangesMachine)
}

// sudo runs its command as root. -s, -i and their kin open a root shell: never. Other options than
// -n need a person. VAR=value before the command sets its environment: never.
func sudo(c cmd) Verdict {
	args := c.args
	opt := Verdict{Class: Read, Rule: RuleRead}
	list := false
	for len(args) > 0 {
		t := args[0].text
		if t == "--" {
			args = args[1:]
			break
		}
		if !strings.HasPrefix(t, "-") || t == "-" {
			break
		}
		args = args[1:]
		if strings.HasPrefix(t, "--") {
			name, _, eq := strings.Cut(t, "=")
			switch name {
			case "--shell", "--login":
				return withSudo(never(RuleRootShell))
			case "--non-interactive":
			case "--list":
				list = true
			case "--user", "--group", "--other-user", "--close-from", "--host", "--prompt", "--role", "--type",
				"--command-timeout", "--chdir", "--chroot":
				if !eq && len(args) > 0 {
					args = args[1:]
				}
				opt = worst(opt, person(RuleSudoOption))
			case "--edit":
				return withSudo(sudoEdit(args))
			default:
				opt = worst(opt, person(RuleSudoOption))
			}
			continue
		}
		for j := 1; j < len(t); j++ {
			switch ch := t[j]; {
			case ch == 's' || ch == 'i':
				return withSudo(never(RuleRootShell))
			case ch == 'n':
			case ch == 'l':
				list = true
			case ch == 'e':
				return withSudo(sudoEdit(args))
			case strings.IndexByte("ugUChprtTDR", ch) >= 0:
				if j == len(t)-1 && len(args) > 0 {
					args = args[1:]
				}
				// Look on in the rest for -s or -i, as in -iu root.
				for _, r := range t[j+1:] {
					if r == 's' || r == 'i' {
						return withSudo(never(RuleRootShell))
					}
				}
				opt = worst(opt, person(RuleSudoOption))
				j = len(t)
			default:
				opt = worst(opt, person(RuleSudoOption))
			}
		}
	}
	// A root shell later in the options decided above; now the command.
	if len(args) == 0 {
		if list {
			return withSudo(opt)
		}
		return withSudo(worst(opt, person(RuleUnknownOption)))
	}
	if strings.Contains(args[0].text, "=") {
		return withSudo(never(RuleEnvironment))
	}
	return withSudo(worst(opt, classifyArgv(args, c.ln, c.unseen)))
}

func withSudo(v Verdict) Verdict { v.Sudo = true; return v }

func sudoEdit(files []word) Verdict {
	for _, f := range files {
		if r := protected(f); r != "" {
			return never(r)
		}
	}
	return person(RuleSudoOption)
}

var durationRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[smhd]?$`)

func timeout(c cmd) Verdict {
	args := c.args
	for len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		t := args[0].text
		args = args[1:]
		switch t {
		case "-s", "--signal", "-k", "--kill-after":
			if len(args) == 0 {
				return person(RuleUnknownOption)
			}
			args = args[1:]
		case "--preserve-status", "--foreground", "-v", "--verbose":
		default:
			if !strings.HasPrefix(t, "--signal=") && !strings.HasPrefix(t, "--kill-after=") {
				return never(RuleOtherProgram)
			}
		}
	}
	if len(args) < 2 || !durationRe.MatchString(args[0].text) {
		return never(RuleOtherProgram)
	}
	return inner(c, args[1:])
}

func nice(c cmd) Verdict {
	args := c.args
	for len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		t := args[0].text
		args = args[1:]
		switch {
		case t == "-n" || t == "--adjustment":
			if len(args) == 0 {
				return never(RuleOtherProgram)
			}
			args = args[1:]
		case strings.HasPrefix(t, "--adjustment="), strings.Trim(t[1:], "0123456789") == "" && len(t) > 1,
			strings.HasPrefix(t, "-n") && strings.Trim(t[2:], "-0123456789") == "":
		default:
			return never(RuleOtherProgram)
		}
	}
	return inner(c, args)
}

func ionice(c cmd) Verdict {
	args := c.args
	for len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		t := args[0].text
		args = args[1:]
		switch t {
		case "-c", "-n", "--class", "--classdata":
			if len(args) == 0 {
				return never(RuleOtherProgram)
			}
			args = args[1:]
		case "-t", "--ignore":
		default:
			return never(RuleOtherProgram)
		}
	}
	if len(args) == 0 {
		return read()
	}
	return inner(c, args)
}

// xargs runs a command with arguments read from its input: the command is classified with its
// operands unseen.
func xargs(c cmd) Verdict {
	args := c.args
	for len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		t := args[0].text
		args = args[1:]
		switch {
		case t == "-0" || t == "--null" || t == "-r" || t == "--no-run-if-empty" || t == "-t" || t == "--verbose":
		case t == "-n" || t == "-L" || t == "-P" || t == "-d" || t == "-I" || t == "-s":
			if len(args) == 0 {
				return never(RuleOtherProgram)
			}
			args = args[1:]
		case len(t) > 2 && strings.IndexByte("nLPdIs", t[1]) >= 0 && t[0] == '-' && t[1] != '-':
		case strings.HasPrefix(t, "--max-args=") || strings.HasPrefix(t, "--max-procs=") || strings.HasPrefix(t, "--delimiter="):
		default:
			return never(RuleOtherProgram)
		}
	}
	if len(args) == 0 {
		return read()
	}
	sub := cmd{ln: c.ln, unseen: true}
	return inner(sub, args)
}

// findTests are find's tests and actions that only read, with whether they take a value.
var findTests = map[string]int{
	"-name": 1, "-iname": 1, "-path": 1, "-ipath": 1, "-wholename": 1, "-iwholename": 1, "-type": 1, "-xtype": 1,
	"-size": 1, "-mtime": 1, "-mmin": 1, "-atime": 1, "-amin": 1, "-ctime": 1, "-cmin": 1, "-newer": 1, "-anewer": 1,
	"-cnewer": 1, "-user": 1, "-group": 1, "-uid": 1, "-gid": 1, "-perm": 1, "-maxdepth": 1, "-mindepth": 1,
	"-regex": 1, "-iregex": 1, "-regextype": 1, "-links": 1, "-inum": 1, "-samefile": 1, "-printf": 1, "-fstype": 1,
	"-lname": 1, "-ilname": 1, "-used": 1, "-print": 0, "-print0": 0, "-ls": 0, "-xdev": 0, "-mount": 0,
	"-follow": 0, "-empty": 0, "-readable": 0, "-writable": 0, "-executable": 0, "-nouser": 0, "-nogroup": 0,
	"-prune": 0, "-quit": 0, "-true": 0, "-false": 0, "-a": 0, "-o": 0, "-and": 0, "-or": 0, "-not": 0, "!": 0,
	"(": 0, ")": 0, ",": 0, "-depth": 0, "-daystart": 0, "-noleaf": 0, "-ignore_readdir_race": 0,
	"-noignore_readdir_race": 0, "-warn": 0, "-nowarn": 0,
}

// find reads, unless it deletes (never under a system tree), writes a file, or runs a command
// (classified with {} standing for each starting point).
func find(c cmd) Verdict {
	args := c.args
	for len(args) > 0 && (args[0].text == "-H" || args[0].text == "-L" || args[0].text == "-P") {
		args = args[1:]
	}
	var starts []word
	for len(args) > 0 {
		t := args[0].text
		if strings.HasPrefix(t, "-") || t == "!" || t == "(" || t == ")" {
			break
		}
		starts = append(starts, args[0])
		args = args[1:]
	}
	if len(starts) == 0 {
		starts = []word{{text: "."}}
	}
	out := read()
	if secretArgs(starts) {
		out = person(RuleSecretFile)
	}
	for i := 0; i < len(args); i++ {
		t := args[i].text
		if n, ok := findTests[t]; ok {
			i += n
			continue
		}
		switch t {
		case "-delete":
			v := person(RuleChangesMachine)
			for _, s := range starts {
				if systemTree(s) {
					v = never(RuleRecursiveDelete)
				}
			}
			out = worst(out, v)
		case "-fprint", "-fprint0", "-fls", "-fprintf":
			if i+1 >= len(args) {
				return person(RuleUnknownOption)
			}
			out = worst(out, writeTo(args[i+1], RuleWritesFile))
			i++
			if t == "-fprintf" {
				i++
			}
		case "-exec", "-execdir", "-ok", "-okdir":
			j := i + 1
			for j < len(args) && args[j].text != ";" && args[j].text != "+" {
				j++
			}
			if j >= len(args) || j == i+1 {
				return never(RuleOtherProgram)
			}
			for _, s := range starts {
				if holdsSecrets(s) { // {} is every file below the start, not the start
					out = worst(out, person(RuleSecretFile))
				}
				argv := make([]word, 0, j-i-1)
				for _, a := range args[i+1 : j] {
					if a.text == "{}" {
						a = s
					}
					argv = append(argv, a)
				}
				out = worst(out, classifyArgv(argv, c.ln, false))
			}
			i = j
		default:
			return worst(out, person(RuleUnknownOption))
		}
	}
	return out
}

// sedScript is a sed script Epiak can read: addresses, and the commands p, d, q, = and
// s/re/replacement/flags with the flags g, p, i, I and a number. Every other command (w, e, r, …)
// can write a file or run one and is not read.
var sedScript = regexp.MustCompile(`^(((\d+|\$|/[^/\\]*/)(,(\d+|\$|/[^/\\]*/))?)?\s*(p|d|q|=|s/[^/\\]*/[^/\\]*/[gpiI0-9]*)\s*;?\s*)+$`)

func sed(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "nErsuz", shortVal: "e", long: longs("--quiet", "--silent", "--regexp-extended",
		"--separate", "--unbuffered", "--null-data", "--expression=", "--in-place", "--posix", "--debug")})
	inPlace := false
	if o.bad != "" {
		keep, cluster := inPlaceCluster(o.bad)
		if strings.HasPrefix(o.bad, "-i") || strings.HasPrefix(o.bad, "--in-place=") || cluster {
			inPlace = true
			rest := []word{}
			for i, a := range c.args {
				if a.text == o.bad {
					rest = append(rest, c.args[:i]...)
					if keep != "" {
						rest = append(rest, word{text: keep})
					}
					rest = append(rest, c.args[i+1:]...)
					break
				}
			}
			o = parse(rest, optSpec{short: "nErsuz", shortVal: "e", long: longs("--quiet", "--silent", "--regexp-extended",
				"--separate", "--unbuffered", "--null-data", "--expression=", "--posix", "--debug")})
			if o.bad != "" {
				c.ln.executor = true
				return never(RuleRunsCode)
			}
		} else {
			c.ln.executor = true
			return never(RuleRunsCode)
		}
	}
	if o.has("--in-place") {
		inPlace = true
	}
	scripts := []string{}
	for _, f := range o.flags {
		if f.name == "-e" || f.name == "--expression" {
			scripts = append(scripts, f.value)
		}
	}
	files := o.operands
	if len(scripts) == 0 {
		if len(files) == 0 {
			return person(RuleUnknownOption)
		}
		scripts, files = []string{files[0].text}, files[1:]
	}
	for _, s := range scripts {
		if !sedScript.MatchString(strings.TrimSpace(s)) {
			c.ln.executor = true
			return never(RuleRunsCode)
		}
	}
	if !inPlace {
		if secretArgs(files) {
			return person(RuleSecretFile)
		}
		return read()
	}
	out := person(RuleChangesMachine)
	if len(files) == 0 {
		return person(RuleUnknownOption)
	}
	for _, f := range files {
		out = worst(out, writeTo(f, RuleChangesMachine))
	}
	return out
}

// inPlaceCluster reads a cluster of sed's short options that ends in -i and its suffix, as -ni or
// -Ei.bak (#383): it returns the options before i, as a word of their own, and whether it is one.
func inPlaceCluster(a string) (string, bool) {
	if len(a) < 3 || a[0] != '-' || a[1] == '-' {
		return "", false
	}
	i := strings.IndexByte(a, 'i')
	if i < 2 || strings.Trim(a[1:i], "nErsuz") != "" {
		return "", false
	}
	return "-" + a[1:i], true
}

// awkProgram is an awk program that cannot run a command, write a file or read another.
var awkForbidden = regexp.MustCompile(`system|getline|[|>]|@|close|fflush|ENVIRON|PROCINFO|ARGV|ARGC`)

func awk(c cmd) Verdict {
	o := parse(c.args, optSpec{shortVal: "Fv"})
	if o.bad != "" || len(o.operands) == 0 || awkForbidden.MatchString(o.operands[0].text) {
		c.ln.executor = true
		return never(RuleRunsCode)
	}
	if secretArgs(o.operands[1:]) {
		return person(RuleSecretFile)
	}
	return read()
}

// rm deletes: never under a system tree when recursive, or when what it deletes is unseen.
func rm(c cmd) Verdict {
	recursive, noPreserve := false, false
	var targets []word
	endOpts := false
	for _, a := range c.args {
		t := a.text
		switch {
		case endOpts || !strings.HasPrefix(t, "-") || t == "-":
			targets = append(targets, a)
		case t == "--":
			endOpts = true
		case t == "--recursive":
			recursive = true
		case t == "--no-preserve-root":
			noPreserve = true
		case strings.HasPrefix(t, "--"):
		default:
			if strings.ContainsAny(t[1:], "rR") {
				recursive = true
			}
		}
	}
	if c.name == "rmdir" {
		recursive = false
	}
	if noPreserve {
		return never(RuleRecursiveDelete)
	}
	out := person(RuleChangesMachine)
	if recursive && (c.unseen || len(targets) == 0) {
		return never(RuleRecursiveDelete)
	}
	for _, t := range targets {
		if recursive && systemTree(t) {
			out = worst(out, never(RuleRecursiveDelete))
		}
		if r := protected(t); r != "" {
			out = worst(out, never(r))
		}
	}
	return out
}

// writer changes files; every operand (all of them, or only the last, the destination) is checked
// against what never changes.
func writer(c cmd, all bool) Verdict {
	var ops []word
	var target word
	for i := 0; i < len(c.args); i++ {
		a := c.args[i]
		switch {
		case a.text == "-t" || a.text == "--target-directory":
			if i+1 < len(c.args) {
				target = c.args[i+1]
				ops = append(ops, c.args[i+1])
				i++
			}
		case strings.HasPrefix(a.text, "--target-directory="):
			target = word{text: strings.TrimPrefix(a.text, "--target-directory=")}
			ops = append(ops, target)
		case !strings.HasPrefix(a.text, "-") || a.text == "-":
			ops = append(ops, a)
		}
	}
	if c.name == "tee" {
		out := read()
		for _, o := range ops {
			out = worst(out, writeTo(o, RuleWritesFile))
		}
		return out
	}
	check := ops
	if !all && len(ops) > 0 {
		check = ops[len(ops)-1:]
	}
	out := person(RuleChangesMachine)
	for _, o := range check {
		out = worst(out, writeTo(o, RuleChangesMachine))
	}
	// The destination may be a directory: what is written is then destination/name of each source
	// (cp /tmp/passwd /etc, cp -t /etc/ssh /tmp/sshd_config).
	if len(ops) > 1 && c.name != "touch" && c.name != "mkdir" && c.name != "truncate" {
		dirs := []word{ops[len(ops)-1]}
		if target.text != "" {
			dirs = append(dirs, target)
		}
		for _, d := range dirs {
			for _, src := range ops {
				if src.text == d.text {
					continue
				}
				if src.glob { // any name: every kept file of that directory
					for _, k := range keptPaths {
						if path.Dir(k) == cleanPath(d) {
							out = worst(out, writeTo(word{text: k}, RuleChangesMachine))
						}
					}
					continue
				}
				out = worst(out, writeTo(word{text: strings.TrimSuffix(d.text, "/") + "/" + path.Base(src.text), tilde: d.tilde}, RuleChangesMachine))
			}
		}
	}
	return out
}

// execMode is a numeric mode that lets someone execute.
var execMode = regexp.MustCompile(`^[0-7]*[1357][0-7]*$`)

// chmod and its kin: never on what keeps people in, never recursively on a system tree.
func chmod(c cmd) Verdict {
	recursive := false
	var ops []word
	for _, a := range c.args {
		t := a.text
		switch {
		case t == "--recursive" || t == "-R" || len(t) > 1 && t[0] == '-' && t[1] != '-' && strings.Contains(t, "R"):
			recursive = true
		case strings.HasPrefix(t, "-") && len(t) > 1 && strings.Trim(t[1:], "rwxXst") != "":
		default:
			ops = append(ops, a)
		}
	}
	if c.name == "chmod" && len(ops) > 0 {
		m := ops[0].text
		if strings.Contains(m, "x") || execMode.MatchString(m) {
			c.ln.executor = true
		}
	}
	out := person(RuleChangesMachine)
	if len(ops) < 2 {
		return out
	}
	for _, o := range ops[1:] {
		if r := protected(o); r != "" {
			out = worst(out, never(r))
		}
		if recursive && systemTree(o) {
			out = worst(out, never(RuleRecursiveChange))
		}
	}
	return out
}

func dd(c cmd) Verdict {
	out := person(RuleChangesMachine)
	for _, a := range c.args {
		if v, ok := strings.CutPrefix(a.text, "of="); ok {
			out = worst(out, writeTo(word{text: v, glob: a.glob}, RuleChangesMachine))
		}
		if v, ok := strings.CutPrefix(a.text, "if="); ok && secretPath(word{text: v, glob: a.glob}) {
			out = worst(out, person(RuleSecretFile))
		}
	}
	return out
}

// curl reads a page of the host itself; anything sent, saved or fetched from elsewhere needs a
// person.
func curl(c cmd) Verdict {
	c.ln.downloader = true
	o := parse(c.args, optSpec{short: "sSfLIikv46", shortVal: "mwHAoXu", long: longs("--silent", "--show-error", "--fail",
		"--location", "--head", "--include", "--insecure", "--verbose", "--max-time=", "--connect-timeout=", "--write-out=",
		"--header=", "--user-agent=", "--output=", "--request=", "--user=", "--http1.1", "--http2", "--ipv4", "--ipv6",
		"--compressed", "--fail-with-body", "--no-progress-meter", "--url=")})
	if o.bad != "" {
		return person(RuleUnknownOption)
	}
	out := read()
	for _, f := range o.flags {
		switch f.name {
		case "-o", "--output":
			out = worst(out, writeTo(word{text: f.value}, RuleWritesFile))
		case "-X", "--request":
			if f.value != "GET" && f.value != "HEAD" {
				out = worst(out, person(RuleChangesMachine))
			}
		case "-w", "--write-out", "-H", "--header":
			if strings.HasPrefix(f.value, "@") { // read from a file
				out = worst(out, person(RuleSecretFile))
			}
		}
	}
	urls := o.operands
	for _, f := range o.flags { // every --url is fetched, not the first
		if f.name == "--url" {
			urls = append(urls, word{text: f.value})
		}
	}
	if len(urls) == 0 {
		return worst(out, person(RuleUnknownOption))
	}
	for _, u := range urls {
		if !localURL(u.text) || u.glob {
			out = worst(out, person(RuleOtherAddress))
		}
	}
	return out
}

// localURL says whether an http(s) URL goes to the host itself.
func localURL(raw string) bool {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// kill: process 1 or every process (-1) takes the machine down.
func kill(c cmd) Verdict {
	args := c.args
	if len(args) > 1 && strings.HasPrefix(args[0].text, "-") {
		if args[0].text == "-s" || args[0].text == "-n" {
			args = args[1:]
		}
		args = args[1:]
	}
	for _, a := range args {
		if a.text == "1" || a.text == "-1" {
			return never(RulePower)
		}
	}
	return person(RuleChangesMachine)
}

func pkill(c cmd) Verdict {
	for _, a := range c.args {
		switch a.text {
		case "sshd", "ssh":
			return never(RuleSSH)
		case "systemd", "init":
			return never(RulePower)
		}
	}
	return person(RuleChangesMachine)
}

// sshUnits and networkUnits restart into a machine nobody can reach when they go wrong.
var sshUnits = map[string]bool{"ssh": true, "sshd": true, "ssh.socket": true, "sshd.socket": true, "openssh-server": true,
	"ssh.service": true, "sshd.service": true}

var networkUnits = []string{"networking", "systemd-networkd", "NetworkManager", "network", "netplan", "systemd-resolved",
	"wpa_supplicant", "ufw", "firewalld", "nftables", "iptables", "netfilter-persistent", "ifup@"}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]+$`)

// unit classifies an action on one unit: v when the unit is plain, else what the unit makes it.
func unit(name string, v Verdict) Verdict {
	if !unitRe.MatchString(name) || strings.HasPrefix(name, "-") {
		return person(RuleUnknownOption)
	}
	base := strings.TrimSuffix(name, ".service")
	if sshUnits[name] || sshUnits[base] {
		return person(RuleMayCutConnection)
	}
	if powerUnits[base] {
		return never(RulePower)
	}
	// systemd's own units and the message bus are not a service somebody installed: starting or
	// restarting one can take the machine, or everybody's session, down.
	if strings.HasPrefix(base, "systemd-") || strings.HasPrefix(base, "dbus") || strings.HasPrefix(base, "getty@") ||
		strings.HasPrefix(base, "serial-getty@") || strings.HasPrefix(base, "user@") || base == "polkit" {
		return person(RuleChangesMachine)
	}
	for _, n := range networkUnits {
		if base == n || strings.HasPrefix(base, n) {
			return person(RuleMayCutConnection)
		}
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 && unitTypes[name[i+1:]] {
		// A target, a mount, a socket…: not a plain service.
		switch name {
		case "reboot.target", "poweroff.target", "halt.target", "kexec.target", "rescue.target", "emergency.target":
			return never(RulePower)
		}
		return person(RuleChangesMachine)
	}
	return v
}

// powerUnits are the services behind a power-off, a reboot or a rescue shell: starting one is the
// same as the command.
var powerUnits = map[string]bool{"systemd-poweroff": true, "systemd-reboot": true, "systemd-halt": true, "systemd-kexec": true,
	"systemd-soft-reboot": true, "systemd-suspend": true, "systemd-hibernate": true, "systemd-hybrid-sleep": true,
	"systemd-suspend-then-hibernate": true, "emergency": true, "rescue": true, "debug-shell": true, "halt": true,
	"poweroff": true, "reboot": true, "kexec": true, "systemd-exit": true}

// unitTypes are systemd's unit suffixes other than .service.
var unitTypes = map[string]bool{"socket": true, "target": true, "mount": true, "automount": true, "swap": true, "path": true,
	"timer": true, "slice": true, "scope": true, "device": true}

var systemctlRead = map[string]bool{"status": true, "show": true, "cat": true, "is-active": true, "is-enabled": true,
	"is-failed": true, "is-system-running": true, "list-units": true, "list-unit-files": true, "list-sockets": true,
	"list-timers": true, "list-dependencies": true, "list-jobs": true, "show-environment": true, "get-default": true,
	"list-machines": true}

func systemctl(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "laq", shortVal: "tnpP", long: longs("--no-pager", "--full", "--all", "--failed",
		"--state=", "--type=", "--lines=", "--plain", "--no-legend", "--quiet", "--value", "--property=", "--system",
		"--no-ask-password", "--output=")})
	if o.bad != "" {
		return person(RuleUnknownOption)
	}
	if len(o.operands) == 0 {
		return read()
	}
	verb, units := o.operands[0].text, o.operands[1:]
	if systemctlRead[verb] {
		return reader(c)
	}
	var each Verdict
	switch verb {
	case "start", "restart", "try-restart", "reload-or-restart", "try-reload-or-restart":
		each = safe(RuleRestartService)
	case "reload":
		each = safe(RuleReloadService)
	case "reset-failed":
		if len(units) == 0 {
			return safe(RuleRestartService)
		}
		each = safe(RuleRestartService)
	case "daemon-reload":
		if len(units) > 0 {
			return person(RuleUnknownOption)
		}
		return safe(RuleReloadService)
	case "reboot", "poweroff", "halt", "kexec", "soft-reboot", "suspend", "hibernate", "hybrid-sleep", "suspend-then-hibernate":
		v := person(RulePower)
		v.Alone = true
		return v
	case "isolate", "rescue", "emergency", "default", "switch-root":
		return never(RulePower)
	case "stop", "disable", "mask", "kill", "freeze", "clean":
		for _, u := range units {
			if sshUnits[u.text] || sshUnits[strings.TrimSuffix(u.text, ".service")] {
				return never(RuleSSH)
			}
		}
		return person(RuleChangesMachine)
	default:
		return person(RuleChangesMachine)
	}
	if len(units) == 0 {
		return person(RuleUnknownOption)
	}
	out := each
	for _, u := range units {
		if u.glob {
			return person(RuleUnknownOption)
		}
		out = worst(out, unit(u.text, each))
	}
	return out
}

func service(c cmd) Verdict {
	if len(c.args) == 1 && c.args[0].text == "--status-all" {
		return read()
	}
	if len(c.args) != 2 || c.args[0].glob {
		return person(RuleUnknownOption)
	}
	name, action := c.args[0].text, c.args[1].text
	switch action {
	case "status":
		return read()
	case "restart", "start", "try-restart", "force-reload":
		return unit(name, safe(RuleRestartService))
	case "reload":
		return unit(name, safe(RuleReloadService))
	case "stop":
		if sshUnits[name] {
			return never(RuleSSH)
		}
	}
	return person(RuleChangesMachine)
}

func journalctl(c cmd) Verdict {
	args := c.args
	out := read()
	for i := 0; i < len(args); i++ {
		t := args[i].text
		switch {
		case strings.HasPrefix(t, "--"):
			name, _, eq := strings.Cut(t, "=")
			switch name {
			case "--follow":
				return person(RuleNeverEnds)
			case "--vacuum-time", "--vacuum-size", "--vacuum-files":
				_, val, _ := strings.Cut(t, "=")
				if !eq {
					i++
					if i < len(args) {
						val = args[i].text
					}
				}
				// Cleaning old journal is a repair; emptying it erases what happened.
				if name == "--vacuum-time" && vacuumTime.MatchString(val) || name == "--vacuum-size" && vacuumSize.MatchString(val) {
					out = worst(out, safe(RuleCleanJournal))
				} else {
					out = worst(out, person(RuleChangesMachine))
				}
			case "--rotate":
				out = worst(out, safe(RuleCleanJournal))
			case "--unit", "--user-unit", "--lines", "--priority", "--identifier", "--since", "--until", "--output",
				"--grep", "--facility", "--output-fields", "--case-sensitive", "--cursor", "--after-cursor", "--invocation":
				if !eq {
					i++
				}
			case "--boot":
				if !eq && i+1 < len(args) && bootID(args[i+1].text) {
					i++
				}
			case "--no-pager", "--reverse", "--utc", "--no-hostname", "--all", "--catalog", "--pager-end", "--dmesg",
				"--merge", "--quiet", "--list-boots", "--disk-usage", "--no-full", "--full", "--system", "--user",
				"--no-tail", "--show-cursor":
			default:
				return person(RuleUnknownOption)
			}
		case len(t) > 1 && t[0] == '-':
			if bootID(t) {
				continue
			}
			for j := 1; j < len(t); j++ {
				switch ch := t[j]; {
				case ch == 'f':
					return person(RuleNeverEnds)
				case strings.IndexByte("aeklmqrx", ch) >= 0:
				case ch == 'b':
					if j == len(t)-1 && i+1 < len(args) && bootID(args[i+1].text) {
						i++
					}
				case strings.IndexByte("unptSUogI", ch) >= 0:
					if j == len(t)-1 {
						i++
					}
					j = len(t)
				default:
					return person(RuleUnknownOption)
				}
			}
		}
	}
	return out
}

// vacuumTime keeps at least a day of journal, vacuumSize at least 100 MB.
var (
	vacuumTime = regexp.MustCompile(`^[1-9][0-9]*(d|day|days|w|week|weeks|month|months|y|year|years)$`)
	vacuumSize = regexp.MustCompile(`^([1-9][0-9]{2,}M|[1-9][0-9]*G)$`)
)

var bootRe = regexp.MustCompile(`^(-?[0-9]+|[0-9a-f]{32})$`)

func bootID(s string) bool { return bootRe.MatchString(s) }

var dockerRead = map[string]bool{"ps": true, "images": true, "inspect": true, "info": true, "version": true, "top": true,
	"port": true, "diff": true, "history": true}

func docker(c cmd) Verdict {
	args := c.args
	if len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		// Options before the subcommand: another daemon is another machine; the rest is unknown.
		t := args[0].text
		if t == "-H" || strings.HasPrefix(t, "--host") || strings.HasPrefix(t, "--context") || t == "-c" {
			return never(RuleOtherMachine)
		}
		return person(RuleUnknownOption)
	}
	if len(args) == 0 {
		return read()
	}
	sub, rest := args[0].text, args[1:]
	if (sub == "container" || sub == "image" || sub == "network" || sub == "volume" || sub == "system" || sub == "builder" ||
		sub == "compose") && len(rest) > 0 {
		sub, rest = sub+" "+rest[0].text, rest[1:]
	}
	switch sub {
	case "exec", "run", "create", "attach", "container exec", "container run", "container create", "container attach",
		"compose exec", "compose run", "compose up", "compose create":
		c.ln.executor = true
		return never(RuleContainerExec)
	case "logs", "container logs", "compose logs":
		for _, a := range rest {
			if a.text == "-f" || a.text == "--follow" || strings.HasPrefix(a.text, "-") && !strings.HasPrefix(a.text, "--") && strings.Contains(a.text, "f") {
				return person(RuleNeverEnds)
			}
		}
		return read()
	case "stats", "container stats":
		for _, a := range rest {
			if a.text == "--no-stream" {
				return read()
			}
		}
		return person(RuleNeverEnds)
	case "events", "system events":
		for _, a := range rest {
			if strings.HasPrefix(a.text, "--until") {
				return read()
			}
		}
		return person(RuleNeverEnds)
	case "restart", "start", "container restart", "container start", "compose restart":
		for _, a := range rest {
			if strings.HasPrefix(a.text, "-") || a.glob {
				return person(RuleUnknownOption)
			}
		}
		if len(rest) == 0 && sub != "compose restart" {
			return person(RuleUnknownOption)
		}
		return safe(RuleRestartContainer)
	case "image prune", "builder prune":
		for _, a := range rest {
			switch a.text {
			case "-f", "--force":
			default:
				return person(RuleChangesMachine)
			}
		}
		return safe(RuleCleanCache)
	case "container ls", "container inspect", "container top", "container port", "container diff", "image ls", "image inspect",
		"image history", "network ls", "network inspect", "volume ls", "volume inspect", "system df", "system info",
		"compose ps", "compose config", "compose ls", "compose images", "compose top":
		return read()
	}
	if dockerRead[sub] {
		return read()
	}
	return person(RuleChangesMachine)
}

func nginx(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "tTqvV", shortVal: "csp"})
	if o.bad != "" || len(o.operands) > 0 {
		return person(RuleUnknownOption)
	}
	if s, ok := o.value("-s"); ok {
		if (s == "reload" || s == "reopen") && len(o.flags) == 1 {
			return safe(RuleReloadService)
		}
		return person(RuleChangesMachine)
	}
	if o.has("-c") || o.has("-p") { // another configuration can load a module: code as whoever runs nginx
		return person(RuleChangesMachine)
	}
	if o.has("-t") || o.has("-T") || o.has("-v") || o.has("-V") {
		return read()
	}
	return person(RuleChangesMachine)
}

func apachectl(c cmd) Verdict {
	if len(c.args) != 1 {
		return person(RuleUnknownOption)
	}
	switch c.args[0].text {
	case "configtest", "-t", "-S", "-M", "-v", "-V", "status", "fullstatus":
		return read()
	case "graceful":
		return safe(RuleReloadService)
	case "restart":
		return safe(RuleRestartService)
	}
	return person(RuleChangesMachine)
}

func networkctl(c cmd) Verdict {
	if len(c.args) == 0 {
		return read()
	}
	switch c.args[0].text {
	case "list", "status", "lldp", "--no-pager", "-a":
		return read()
	case "renew":
		if len(c.args) == 2 && unitRe.MatchString(c.args[1].text) && !c.args[1].glob {
			return safe(RuleRenewLease)
		}
	case "down", "up", "reconfigure", "forcerenew", "reload":
		return person(RuleMayCutConnection)
	}
	return person(RuleChangesMachine)
}

// packages: the table's subcommands; removing SSH or sudo is never; anything else needs a person.
func packages(table map[string]Verdict) func(cmd) Verdict {
	return func(c cmd) Verdict {
		var sub string
		var pkgs []word
		odd := false
		for _, a := range c.args {
			if strings.HasPrefix(a.text, "-") {
				switch a.text {
				case "-y", "--yes", "--assume-yes", "-q", "-qq", "--quiet", "-s", "--simulate", "--dry-run", "--just-print",
					"-a", "--all-versions", "--installed", "--upgradable", "--names-only", "-n", "--no-install-recommends":
				default: // -o and -c point the program at other directories and hooks
					odd = true
				}
				continue
			}
			if sub == "" {
				sub = a.text
				continue
			}
			pkgs = append(pkgs, a)
		}
		switch sub {
		case "remove", "purge", "autoremove", "erase":
			if v := removesAccess(pkgs); v.Class == Never {
				return v
			}
		}
		if v, ok := table[sub]; ok && !odd {
			return v
		}
		return person(RuleChangesMachine)
	}
}

// removesAccess: removing the SSH server or sudo locks people out.
func removesAccess(pkgs []word) Verdict {
	for _, p := range pkgs {
		n := strings.ToLower(p.text)
		switch {
		case strings.Contains(n, "ssh") || p.glob:
			return never(RuleSSH)
		case strings.HasPrefix(n, "sudo"):
			return never(RuleSudoConfig)
		}
	}
	return person(RuleChangesMachine)
}

func dpkg(c cmd) Verdict {
	if len(c.args) == 0 {
		return person(RuleUnknownOption)
	}
	for _, a := range c.args {
		if strings.Contains(a.text, "invoke") || strings.HasPrefix(a.text, "--status-logger") {
			c.ln.executor = true
			return never(RuleRunsCode) // a hook: a command of its own
		}
	}
	switch c.args[0].text {
	case "-l", "-L", "-s", "-S", "-p", "--list", "--listfiles", "--status", "--search", "--print-avail", "--get-selections",
		"--print-architecture", "-C", "--audit":
		for _, a := range c.args[1:] {
			if strings.HasPrefix(a.text, "-") {
				return person(RuleUnknownOption)
			}
		}
		return read()
	case "-r", "-P", "--remove", "--purge":
		return removesAccess(c.args[1:])
	}
	return person(RuleChangesMachine)
}

// rpmQuery is a cluster of rpm's query letters, with nothing a macro could hide in.
var rpmQuery = regexp.MustCompile(`^-[qV][ailcdfRsv]*$`)

func rpm(c cmd) Verdict {
	if len(c.args) == 0 {
		return person(RuleUnknownOption)
	}
	// --eval and --define expand %(command), --pipe runs one: code, whatever else the line says.
	for _, a := range c.args {
		n, _, _ := strings.Cut(a.text, "=")
		switch n {
		case "--eval", "-E", "--define", "-D", "--undefine", "--pipe", "--rcfile", "--macros", "--load", "--predefine":
			c.ln.executor = true
			return never(RuleRunsCode)
		}
	}
	t := c.args[0].text
	switch {
	case t == "-e" || t == "--erase":
		return removesAccess(c.args[1:])
	case rpmQuery.MatchString(t) || t == "--query" || t == "-V" || t == "--verify":
		for _, a := range c.args[1:] {
			if strings.HasPrefix(a.text, "-") && !rpmQuery.MatchString(a.text) {
				return person(RuleUnknownOption)
			}
		}
		return read()
	}
	return person(RuleChangesMachine)
}

// The firewall: reading it is fine; any change to it can lock everybody out (a default policy, a
// flush, a catch-all DROP, the deletion of the rule that lets SSH in), so every change is never.

func iptables(c cmd) Verdict {
	o := parse(c.args, optSpec{short: "LSnvxw46", shortVal: "t", long: longs("--list", "--list-rules", "--numeric",
		"--verbose", "--exact", "--line-numbers", "--table=", "--wait")})
	if o.bad == "" && o.has("-L", "--list", "-S", "--list-rules") {
		return read()
	}
	return never(RuleFirewall)
}

func nft(c cmd) Verdict {
	for _, a := range c.args {
		switch a.text {
		case "-a", "-n", "-s", "--handle", "--numeric", "--stateless":
		case "list":
			for _, rest := range c.args {
				if rest.text == "-f" || rest.text == "--file" || rest.text == "-i" || rest.text == "--interactive" ||
					strings.HasPrefix(rest.text, "--file=") || rest.text == "-c" || rest.text == "--check" {
					return never(RuleFirewall)
				}
			}
			return read()
		default:
			return never(RuleFirewall)
		}
	}
	return never(RuleFirewall)
}

func ufw(c cmd) Verdict {
	if len(c.args) >= 1 && len(c.args) <= 2 {
		switch c.args[0].text {
		case "status", "version":
			return read()
		case "show":
			if len(c.args) == 2 {
				return read()
			}
		}
	}
	return never(RuleFirewall)
}

func firewallCmd(c cmd) Verdict {
	for _, a := range c.args {
		t := a.text
		switch {
		case t == "--state", strings.HasPrefix(t, "--list-"), strings.HasPrefix(t, "--get-"), strings.HasPrefix(t, "--query-"),
			strings.HasPrefix(t, "--zone="), strings.HasPrefix(t, "--info-"):
		default:
			return never(RuleFirewall)
		}
	}
	return read()
}

var ipObjects = map[string]bool{"a": true, "addr": true, "address": true, "link": true, "l": true, "route": true, "r": true,
	"ro": true, "neigh": true, "n": true, "neighbour": true, "neighbor": true, "rule": true, "ru": true, "maddr": true,
	"m": true, "netconf": true, "ntable": true, "-": true}

func ip(c cmd) Verdict {
	args := c.args
	for len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		switch strings.TrimPrefix(args[0].text, "-") {
		case "4", "6", "s", "stats", "statistics", "d", "details", "br", "brief", "j", "json", "p", "pretty", "o", "oneline",
			"c", "color", "h", "human", "r", "resolve":
			args = args[1:]
		case "n", "netns", "b", "batch", "force":
			return person(RuleUnknownOption)
		default:
			if strings.HasPrefix(args[0].text, "-color=") || strings.HasPrefix(args[0].text, "--color=") {
				args = args[1:]
				continue
			}
			return person(RuleUnknownOption)
		}
	}
	if len(args) == 0 {
		return read()
	}
	if args[0].text == "netns" {
		for _, a := range args[1:] {
			if a.text == "exec" {
				c.ln.executor = true
				return never(RuleOtherProgram)
			}
		}
		if len(args) == 1 || args[1].text == "list" || args[1].text == "show" {
			return read()
		}
		return person(RuleChangesMachine)
	}
	if !ipObjects[args[0].text] {
		return person(RuleChangesMachine)
	}
	if len(args) == 1 {
		return read()
	}
	switch args[1].text {
	case "show", "list", "ls", "lst", "sh", "s", "get":
		return read()
	}
	return person(RuleChangesMachine)
}

// noOptions is a reader that takes file names and nothing else: an option could write a file.
func noOptions(c cmd) Verdict {
	for _, a := range c.args {
		if strings.HasPrefix(a.text, "-") && a.text != "-" {
			return person(RuleUnknownOption)
		}
	}
	return reader(c)
}

// ps reads; with the BSD option e it prints every process' environment, where secrets live.
func ps(c cmd) Verdict {
	for _, a := range c.args {
		t := a.text
		if !strings.HasPrefix(t, "-") && strings.Contains(t, "e") && strings.Trim(t, "abcdefghijklmnopqrstuvwxyzAGHLMNOSTUVXZ") == "" {
			return person(RuleSecretFile)
		}
	}
	return reader(c)
}

// getent reads the system's databases; shadow and gshadow hold the password hashes.
func getent(c cmd) Verdict {
	for _, a := range c.args {
		if a.text == "shadow" || a.text == "gshadow" {
			return person(RuleSecretFile)
		}
	}
	return reader(c)
}

// tablesSave prints the firewall; -f writes it to a file.
func tablesSave(c cmd) Verdict {
	for i := 0; i < len(c.args); i++ {
		switch c.args[i].text {
		case "-c", "--counters":
		case "-t", "--table":
			i++
		default:
			return person(RuleWritesFile)
		}
	}
	return read()
}

// smartctl reads a disk's health: its operand is a device, which a plain reader would refuse.
func smartctl(c cmd) Verdict {
	// -l scterc,N,M and -l scttempint,N set the drive; scterc alone reads it (#703).
	sets := func(log string) bool {
		return strings.HasPrefix(log, "scterc,") || strings.HasPrefix(log, "scttempint")
	}
	for i, a := range c.args {
		t := a.text
		if v, ok := strings.CutPrefix(t, "--log="); ok && sets(v) || i > 0 && c.args[i-1].text == "-l" && sets(t) {
			return person(RuleChangesMachine)
		}
		if !strings.HasPrefix(t, "-") {
			continue
		}
		switch {
		case t == "-a", t == "-x", t == "-i", t == "-H", t == "-c", t == "-A", t == "-l", t == "-d", t == "-n", t == "-j",
			t == "--all", t == "--xall", t == "--info", t == "--health", t == "--capabilities", t == "--attributes",
			t == "--scan", t == "--scan-open", t == "--json", strings.HasPrefix(t, "--log="), strings.HasPrefix(t, "--device="),
			strings.HasPrefix(t, "--nocheck="):
		default: // a test, a setting, an abort
			return person(RuleChangesMachine)
		}
	}
	return read()
}
