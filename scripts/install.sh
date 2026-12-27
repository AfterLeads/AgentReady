#!/bin/sh
# Install the agentready binary from a GitHub release, after checking its SHA-256 checksum, and put its folder on your
# PATH.
#
#   curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | sh -s -- --version 1.1.0
#   sh install.sh --dir "$HOME/bin" --no-modify-path
#
# What the PATH step changes, and how to undo it: docs/install.md. In short, it adds one line, which ends with the text
# in "mark" below, to the startup files of your shell.
set -eu

repo="https://github.com/AfterLeads/AgentReady"
mark="# added by the AgentReady installer"

usage() {
	cat <<'USAGE'
Install agentready from a GitHub release, after checking its SHA-256 checksum, and put its folder on your PATH.

  sh install.sh [--version X] [--dir D] [--no-modify-path]

  --version X        the release to install (default: the latest release)
  --dir D            where to put the binary (default: $AGENTREADY_INSTALL_DIR, else $HOME/.local/bin)
  --no-modify-path   leave PATH and your shell's startup files as they are

Environment:
  AGENTREADY_INSTALL_DIR      the same as --dir
  AGENTREADY_NO_MODIFY_PATH   set to 1, the same as --no-modify-path
  AGENTREADY_BASE_URL         where the release files are, for a mirror (default: the project's GitHub releases)
USAGE
}

say() { printf '%s\n' "$*"; }
fail() { printf 'install: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "this script needs $1"; }
# on reads a yes-or-no variable: unset, empty, 0 and false mean no.
on() { case "$1" in '' | 0 | [Ff]alse | FALSE | [Nn] | [Nn]o | NO | [Oo]ff | OFF) return 1 ;; esac; }

# main holds the whole run, so that a download that breaks off in the middle of this script runs nothing.
main() {
	version=""
	dir="${AGENTREADY_INSTALL_DIR:-${HOME:+$HOME/.local/bin}}"
	modify=1
	if on "${AGENTREADY_NO_MODIFY_PATH:-}"; then modify=0; fi
	while [ $# -gt 0 ]; do
		case "$1" in
		--version) [ -n "${2:-}" ] || fail "--version needs a value"; version="${2#v}"; shift 2 ;;
		--dir) [ -n "${2:-}" ] || fail "--dir needs a value"; dir="$2"; shift 2 ;;
		--no-modify-path) modify=0; shift ;;
		--help | -h) usage; exit 0 ;;
		*) fail "unknown option $1 (see --help)" ;;
		esac
	done

	[ -n "$dir" ] || fail "HOME is not set; name a folder with --dir"
	case "$dir" in # a shell leaves ~ as it is between quotes
	\~) dir="${HOME:-}" ;;
	\~/*) dir="${HOME:-}/${dir#??}" ;;
	/*) ;;
	*) dir="$PWD/$dir" ;;
	esac
	person="${SUDO_USER:-${DOAS_USER:-}}"
	sudo=0
	if [ "$(id -u)" = 0 ] && [ -n "$person" ] && [ "$person" != root ]; then sudo=1; fi
	if [ "$sudo" = 1 ] && [ "${HOME:-}" != "$(root_home)" ]; then
		# Everything made now would belong to root in another user's home folder, and block that user later.
		case "$dir" in
		"${HOME:-}"/*) fail "this runs with administrator rights, in the home folder of $person; run it again without sudo, it needs none. Nothing was installed" ;;
		esac
	fi

	tools
	target
	new=""
	tmp="$(mktemp -d 2>/dev/null || mktemp -d -t agentready 2>/dev/null)" || fail "cannot make a temporary folder in ${TMPDIR:-/tmp}"
	trap 'rm -rf "$tmp"; [ -z "$new" ] || rm -f "$new"' EXIT
	trap 'exit 1' HUP INT TERM
	download
	place
	set_path
	other_copies
}

# tools picks the programs that download and check.
tools() {
	need uname
	need tar
	need awk
	if command -v curl >/dev/null 2>&1; then
		fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
		final_url() { curl -fsSLI --retry 3 -o /dev/null -w '%{url_effective}' "$1"; }
	elif command -v wget >/dev/null 2>&1; then
		fetch() { wget -q -O "$2" "$1"; }
		final_url() { wget -q -S -O /dev/null "$1" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1 | tr -d '\r'; }
	else
		fail "this script needs curl or wget"
	fi
	if command -v sha256sum >/dev/null 2>&1; then
		sha() { sha256sum <"$1" | cut -d' ' -f1; }
	elif command -v shasum >/dev/null 2>&1; then
		sha() { shasum -a 256 <"$1" | cut -d' ' -f1; }
	else
		fail "this script needs sha256sum or shasum to check the download"
	fi
}

# target names the release archive for this computer.
target() {
	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "unsupported system $(uname -s); on Windows use install.ps1" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "unsupported processor $(uname -m)" ;;
	esac
	if [ -z "$version" ]; then
		[ -z "${AGENTREADY_BASE_URL:-}" ] || fail "--version is required with AGENTREADY_BASE_URL"
		tag_url="$(final_url "$repo/releases/latest")" || fail "could not find the latest release"
		version="${tag_url##*/}"
		version="${version#v}"
		case "$version" in
		[0-9]*) ;;
		*) fail "could not find the latest release (got '$tag_url')" ;;
		esac
	fi
	base="${AGENTREADY_BASE_URL:-$repo/releases/download/v$version}"
	name="agentready_${version}_${os}_${arch}"
}

download() {
	say "Downloading agentready $version for $os/$arch"
	fetch "$base/$name.tar.gz" "$tmp/$name.tar.gz" || fail "download failed: $base/$name.tar.gz"
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || fail "download failed: $base/SHA256SUMS"
	want="$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$tmp/SHA256SUMS")"
	[ -n "$want" ] || fail "SHA256SUMS has no line for $name.tar.gz"
	got="$(sha "$tmp/$name.tar.gz")"
	[ "$want" = "$got" ] || fail "checksum mismatch for $name.tar.gz: expected $want, got $got; nothing was installed"
	say "Checksum verified ($got)"
}

# place puts the program into its folder in one step, and only once it ran: until then the version that is there stays,
# because the git hooks of every project call it.
place() {
	tar -xzf "$tmp/$name.tar.gz" -C "$tmp" || fail "cannot unpack $name.tar.gz; nothing was installed"
	[ -f "$tmp/$name/agentready" ] || fail "the archive has no $name/agentready"
	mkdir -p -- "$dir" || fail "cannot create the folder $dir"
	dir="$(CDPATH='' cd -- "$dir" && pwd)" # a PATH entry has to be a full path
	[ ! -d "$dir/agentready" ] || fail "$dir/agentready is a folder; choose another place with --dir"
	new="$(mktemp "$dir/agentready.new.XXXXXX")" || fail "cannot write to $dir"
	cp "$tmp/$name/agentready" "$new" || fail "cannot write to $dir; nothing was installed"
	chmod 0755 "$new"
	about="$("$new" version </dev/null)" || fail "the downloaded program does not run on this computer; nothing was installed"
	mv -f "$new" "$dir/agentready"
	new=""
	say "Installed $dir/agentready"
	say "$about"
}

# --- PATH ---

on_path() {
	case ":${PATH:-}:" in
	*":$dir:"* | *":$dir/:"*) return 0 ;;
	esac
	return 1
}

# set_path makes agentready run from any folder and says what it did and what is left to do.
set_path() {
	changed="" present="" refused="" rival="" rival_file="" put=0
	shell="${SHELL:-sh}"
	shell="${shell##*/}"
	say ""
	case "$dir" in
	*:* | *"
"*)
		say "agentready runs as $dir/agentready. Its folder cannot be on PATH, because the name holds a colon or a line break."
		return 0
		;;
	esac
	sh_dir="$(sh_quote "$dir")"
	if on_path; then
		case "$dir" in
		/usr/local/bin | /usr/bin | /bin | /opt/homebrew/bin) # on every program's PATH, not only on this terminal's
			say "agentready runs from any folder: $dir is on your PATH."
			return 0
			;;
		esac
	fi
	if [ "$modify" = 0 ]; then
		say "Your PATH was left as it is. To run agentready from any folder, add this line to your shell's startup file:"
		say "  $(path_command)"
		return 0
	fi
	if [ -n "${GITHUB_PATH:-}" ]; then # GitHub Actions: the later steps of the job get what this file lists
		line_end "$GITHUB_PATH"
		if grep -qxF -- "$dir" "$GITHUB_PATH" 2>/dev/null || (printf '%s%s\n' "$nl" "$dir" >>"$GITHUB_PATH") 2>/dev/null; then
			put=1
			say "The next steps of this job find agentready on their PATH."
		else
			say "Could not write to GITHUB_PATH. Add $dir to PATH in the job."
		fi
		return 0
	fi
	if on "${CI:-}"; then # a build machine: startup files are not read there, or outlive the job
		if on_path; then
			say "agentready runs from any folder in this job: $dir is on its PATH."
		else
			say "This is a CI machine, so no startup file was changed. Add $dir to PATH in the job."
		fi
		return 0
	fi
	if [ -z "${HOME:-}" ] || [ ! -d "$HOME" ]; then
		say "HOME is not a folder, so no startup file was changed. Add $dir to PATH yourself."
		return 0
	fi
	if [ "$sudo" = 1 ] && [ "$HOME" != "$(root_home)" ]; then
		say "This ran with sudo, so your startup files were left as they are. To run agentready from any folder, add this line to one:"
		say "  $(path_command)"
		return 0
	fi
	# Also when this terminal has the folder on its PATH: that says nothing about the next one, and where the folder is
	# there already the line does nothing.
	startup_files
	report
	[ "$sudo" = 0 ] || say "This ran with sudo, so it is installed for root. To install it for your own user, run it again without sudo."
}

root_home() { (cd ~root 2>/dev/null && pwd) || echo /root; }

# sh_quote writes a path for a double-quoted place in a POSIX shell, with $HOME for the home folder.
# shellcheck disable=SC2016 # $HOME is for the shell that reads the line later
sh_quote() {
	case "${HOME:-}" in
	/?*)
		case "$1" in
		"$HOME"/*) printf '"$HOME%s"' "$(printf '%s' "${1#"$HOME"}" | sed 's/[\\"$`]/\\&/g')"; return 0 ;;
		esac
		;;
	esac
	printf '"%s"' "$(printf '%s' "$1" | sed 's/[\\"$`]/\\&/g')"
}

# quote_fish is the same for fish, where only a backslash and a quote are special between single quotes.
quote_fish() {
	case "${HOME:-}" in
	/?*)
		case "$1" in
		"$HOME"/*) printf "\"\$HOME\"'%s'" "$(printf '%s' "${1#"$HOME"}" | sed "s/[\\\\']/\\\\&/g")"; return 0 ;;
		esac
		;;
	esac
	printf "'%s'" "$(printf '%s' "$1" | sed "s/[\\\\']/\\\\&/g")"
}

# path_command is what a person types to use agentready in the terminal that is open now.
# shellcheck disable=SC2016 # $PATH too
path_command() {
	if [ "$shell" = fish ]; then
		printf 'set -gx PATH %s $PATH' "$(quote_fish "$dir")"
	else
		printf 'export PATH=%s' "${sh_dir%\"}:\$PATH\""
	fi
}

# startup_files adds the PATH line to the startup files the person's shells read.
startup_files() {
	line="case \":\${PATH:-}:\" in *\":${sh_dir#\"}"
	line="${line%\"}:\"*) ;; *) export PATH=${sh_dir%\"}\${PATH:+:\$PATH}\" ;; esac $mark"

	# bash, dash, ksh and the desktop. A login bash reads the first of .bash_profile, .bash_login and .profile only, so a
	# new .bash_profile would switch the others off: none but .profile is ever created.
	login=0
	for f in .bash_profile .bash_login .profile; do
		if [ -e "$HOME/$f" ]; then
			add_line "$HOME/$f"
			login=1
		fi
	done
	case "$shell" in
	sh | bash | dash | ash | ksh* | mksh) [ "$login" = 1 ] || add_line "$HOME/.profile" ;;
	esac
	if [ -e "$HOME/.bashrc" ] || { [ "$shell" = bash ] && [ "$os" = linux ]; }; then
		add_line "$HOME/.bashrc"
	fi

	if [ -e "$HOME/.kshrc" ]; then add_line "$HOME/.kshrc"; else
		case "$shell" in ksh*) add_line "$HOME/.kshrc" ;; esac
	fi
	if [ "$shell" = mksh ] || [ -e "$HOME/.mkshrc" ]; then add_line "$HOME/.mkshrc"; fi

	# zsh. ZDOTDIR is often set in .zshenv without being exported, so zsh is asked for it; the word before the answer
	# parts it from whatever else .zshenv prints.
	zdot="${ZDOTDIR:-}"
	if command -v zsh >/dev/null 2>&1; then
		zdot="$(zsh -c 'printf "zdotdir=%s" "${ZDOTDIR:-}"' </dev/null 2>/dev/null)" || zdot=""
		case "$zdot" in *zdotdir=*) zdot="${zdot##*zdotdir=}" ;; *) zdot="${ZDOTDIR:-}" ;; esac
	fi
	case "$zdot" in /*) ;; *) zdot="$HOME" ;; esac
	if [ "$shell" = zsh ] || [ -e "$zdot/.zshrc" ]; then add_line "$zdot/.zshrc"; fi

	# fish reads every file in conf.d; this one is AgentReady's own.
	conf="${XDG_CONFIG_HOME:-$HOME/.config}/fish"
	if [ "$shell" = fish ] || [ -d "$conf" ]; then
		line="contains -- $(quote_fish "$dir") \$PATH; or set -gx PATH $(quote_fish "$dir") \$PATH $mark"
		add_line "$conf/conf.d/agentready.fish"
	fi
}

# add_line appends the line to a startup file that does not have it. Appending keeps everything the file holds, its
# permissions and, for a symbolic link, the link.
add_line() {
	if [ -f "$1" ] && grep -qxF -- "$line" "$1" 2>/dev/null; then
		present="$present${present:+, }$(short "$1")"
		# A line for another folder further down, from an install into another place, puts that folder first.
		last="$(grep -F -- "$mark" "$1" 2>/dev/null | tail -n 1)"
		if [ "$last" != "$line" ] && [ -z "$rival" ]; then rival="$last" rival_file="$1"; fi
		return 0
	fi
	kind=startup-file nl="" size=""
	if [ -e "$1" ]; then
		line_end "$1"
		size="$(wc -c <"$1" 2>/dev/null | tr -d ' ')"
	else
		[ -h "$1" ] || kind=created-file # a link whose target is missing is the person's
		mkdir -p -- "$(dirname "$1")" 2>/dev/null || :
	fi
	if (printf '%s%s\n' "$nl" "$line" >>"$1") 2>/dev/null && grep -qxF -- "$line" "$1" 2>/dev/null; then
		changed="$changed${changed:+, }$(short "$1")"
		remember "$kind" "$1"
		return 0
	fi
	refused="$refused${refused:+, }$(short "$1")"
	# A full disk can leave half a line, which every new terminal would complain about: cut the file back.
	if [ -f "$1" ] && [ -n "$size" ] && [ "$(wc -c <"$1" | tr -d ' ')" -gt "$size" ]; then
		dd if=/dev/null of="$1" bs=1 seek="$size" 2>/dev/null || :
	fi
}

# line_end sets nl to what a file needs at its end before another line: one that does not end, or that ends in a
# backslash, would run into it.
line_end() {
	nl=""
	[ -s "$1" ] || return 0
	if [ -n "$(tail -c 1 "$1" 2>/dev/null)" ]; then
		nl="
"
	fi
	case "$(tail -n 1 "$1" 2>/dev/null)" in
	*\\) nl="$nl
" ;;
	esac
}

# remember notes the file, so that 'agentready uninstall --global' finds the line wherever it is. Failing to is no
# error: it also looks in the usual places.
remember() {
	if [ -n "${AGENTREADY_HOME:-}" ]; then
		data="$AGENTREADY_HOME"
	elif [ "$os" = darwin ]; then
		data="$HOME/Library/Application Support/agentready"
	else
		data="${XDG_DATA_HOME:-$HOME/.local/share}/agentready"
	fi
	(umask 077 && mkdir -p -- "$data" && printf '%s %s\n' "$1" "$2" >>"$data/installer.txt") 2>/dev/null || :
}

short() {
	case "$1" in
	"$HOME"/*) printf '~%s' "${1#"$HOME"}" ;;
	*) printf '%s' "$1" ;;
	esac
}

# report says what set_path did, for a shell this script knows and for one it does not.
report() {
	known=1
	case "$shell" in
	sh | bash | dash | ash | ksh* | mksh | zsh | fish) ;;
	*) known=0 ;;
	esac
	if [ "$known" = 0 ]; then
		[ -z "$changed$present" ] || say "Added $(short "$dir") to the PATH of your other shells, in $changed${changed:+${present:+, }}$present."
		say "Your shell is $shell, which this script cannot set up. Add $dir to its PATH; until then, run $dir/agentready."
		return 0
	fi
	if [ -n "$changed" ]; then
		say "Added $(short "$dir") to your PATH, in $changed."
	elif [ -n "$present" ] && ! on_path; then
		say "$(short "$dir") was added to your PATH before, in $present, but this terminal was opened before that."
	fi
	if [ -n "$changed$present" ]; then
		put=1
		if on_path; then
			say "agentready runs from any folder, in this terminal and in new ones."
		else
			again="Open a new terminal"
			case "$os $shell $changed$present" in
			*.bashrc*) ;;
			"linux sh "* | "linux dash "* | "linux ash "*) again="Log out and in again" ;; # these read .profile only then
			esac
			say "$again to run agentready from any folder. To use it in this one too, run:"
			say "  $(path_command)"
		fi
		[ -n "$changed" ] || say "If a new terminal does not find it, run it as $dir/agentready."
	fi
	if [ -n "$refused" ]; then
		say "Could not write to $refused. Add this line to your shell's startup file yourself:"
		say "  $(path_command)"
	fi
	if [ -n "$rival" ]; then
		put=0
		say "An earlier install into another folder comes first in new terminals. If you do not need it, delete this line from $(short "$rival_file"):"
		say "  $rival"
	fi
}

# other_copies names every other agentready on PATH: which one runs would otherwise be a surprise.
other_copies() {
	ours="$(sha "$dir/agentready")"
	first="" list=""
	set -f # a folder name on PATH is no pattern
	IFS=:
	for d in ${PATH:-}; do
		[ -n "$d" ] || d=.
		if [ "$d" = "$dir" ] || [ "$d" = "$dir/" ]; then
			[ -n "$first" ] || first=ours
		elif [ -f "$d/agentready" ] && [ -x "$d/agentready" ] && [ "$(sha "$d/agentready")" != "$ours" ]; then
			[ -n "$first" ] || first="$d/agentready"
			case "$list" in *"  $d/agentready"*) ;; *) list="$list
  $d/agentready" ;; esac
		fi
	done
	unset IFS
	set +f
	[ -n "$list" ] || return 0
	say ""
	if [ "$first" = ours ]; then
		say "There is also another agentready on your PATH:$list"
		say "The one installed now comes first."
	elif ! on_path && [ "$put" = 1 ]; then
		say "There is also another agentready on your PATH:$list"
		say "The one installed now comes first in new terminals."
	else
		say "Another agentready comes first on your PATH, so that one runs when you type agentready:$list"
		say "Delete it if you do not need it, or put $dir before its folder."
	fi
	say "If it is an older AgentReady, the projects set up with it keep calling it: run 'agentready hooks repair' and 'agentready adapter update' in each before you delete it."
}

# In a condition, so that a download that breaks off in the last line runs nothing either.
if true; then main "$@"; fi
