package daemon

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// The adversarial reviewer's command policy (adversarial.go): what its aside
// session may run when it asks for permission. An allowlist all the way
// down: the command line is split by a small shell lexer that refuses every
// operator and expansion but && || | ;, and every simple command in it must
// be one of the forms below, with arguments checked one by one. Test runners
// must name what they test: a whole suite takes the machine's memory from
// every other agent. Nothing may write a file: no redirect, no output flag,
// no snapshot or golden update. Nothing may read outside the worktree.

// reviewCommandAllowed says whether the reviewer may run command.
func reviewCommandAllowed(command string) bool {
	commands, ok := shellCommands(command)
	if !ok || len(commands) == 0 {
		return false
	}
	for _, words := range commands {
		words = withoutSafeEnv(words)
		if len(words) >= 3 && words[0] == "timeout" && durationRE.MatchString(words[1]) {
			words = words[2:]
		}
		if len(words) == 0 || !allowedCommand(words) {
			return false
		}
		// Inside the worktree only: no absolute path, no home, no way up.
		// Snapshot and golden updates are refused by each runner's flag and
		// environment allowlists, not by word: ./internal/update is a
		// package like any other.
		for _, w := range words {
			if outsideWorktree(w) {
				return false
			}
		}
	}
	return true
}

// outsideWorktree says whether a word, or the value of a --flag=value,
// names something outside the worktree: an absolute path (/proc, /etc), a
// home (~), or a step up (..).
func outsideWorktree(w string) bool {
	if _, value, ok := strings.Cut(w, "="); ok && strings.HasPrefix(w, "-") {
		w = value
	}
	if strings.HasPrefix(w, "/") || strings.HasPrefix(w, "~") {
		return true
	}
	// Split at : too: git show HEAD:../x reads a path from a revision.
	return slices.Contains(strings.FieldsFunc(w, func(r rune) bool { return r == '/' || r == ':' }), "..")
}

var durationRE = regexp.MustCompile(`^[0-9]+[smh]?$`)

// shellCommands splits a command line into its simple commands' words. It
// answers false for anything it doesn't fully understand: a lone &,
// subshells, braces, redirects, substitutions, variables, escapes, history,
// comments, newlines, unquoted globs, or an unclosed quote. Single quotes are literal; double
// quotes may not hold $, ` or \.
func shellCommands(line string) ([][]string, bool) {
	var commands [][]string
	var words []string
	var word strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	endCommand := func() bool {
		endWord()
		if len(words) == 0 {
			return false // an operator with no command before it
		}
		commands = append(commands, words)
		words = nil
		return true
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == ' ' || c == '\t':
			endWord()
		case c == '2' && !inWord && strings.HasPrefix(line[i:], "2>&1") && (i+4 == len(line) || strings.IndexByte(" \t|;&", line[i+4]) >= 0):
			// Errors with the output, for | tail: the one redirect taken,
			// as it writes nothing.
			i += 3
		case c == '\'':
			j := strings.IndexByte(line[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			word.WriteString(line[i+1 : i+1+j])
			inWord = true
			i += j + 1
		case c == '"':
			j := strings.IndexByte(line[i+1:], '"')
			if j < 0 {
				return nil, false
			}
			inner := line[i+1 : i+1+j]
			if strings.ContainsAny(inner, "$`\\") {
				return nil, false
			}
			word.WriteString(inner)
			inWord = true
			i += j + 1
		case c == '&' || c == '|':
			if c == '&' && (i+1 >= len(line) || line[i+1] != '&') {
				return nil, false // a lone &: something in the background
			}
			if i+1 < len(line) && line[i+1] == c {
				i++
			}
			if !endCommand() {
				return nil, false
			}
		case c == ';':
			if !endCommand() {
				return nil, false
			}
		case strings.IndexByte("()<>$`\\!{}#\n\r", c) >= 0:
			return nil, false
		case c == '*' || c == '?' || c == '[':
			// An unquoted glob: the shell expands it into names nobody
			// checked, and a file named -i is a flag. Quoted, it is the
			// command's own pattern (find -name '*.go').
			return nil, false
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	endWord()
	if len(words) == 0 {
		return nil, len(commands) == 0 // a trailing operator is refused
	}
	return append(commands, words), true
}

// withoutSafeEnv drops the environment assignments a command may start
// with, when they are ones that can't change what runs. Any other
// assignment stays, and is refused as the command's name.
func withoutSafeEnv(words []string) []string {
	for len(words) > 0 {
		switch words[0] {
		case "CI=1", "CI=true", "NO_COLOR=1", "FORCE_COLOR=0", "CGO_ENABLED=0", "CGO_ENABLED=1", "GOFLAGS=-count=1":
			words = words[1:]
		default:
			return words
		}
	}
	return words
}

// allowedCommand checks one simple command.
func allowedCommand(w []string) bool {
	args := w[1:]
	switch w[0] {
	case "cd", "pwd", "true":
		return w[0] != "pwd" && w[0] != "true" || len(args) == 0
	case "cat", "head", "tail", "wc", "ls", "stat", "which", "echo", "diff":
		return true // they print; none of them writes a file
	case "grep":
		return true
	case "rg":
		return !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--pre") })
	case "sed":
		// sed -n 'N,Mp' file…: printing lines, never a script that writes.
		return len(args) >= 2 && args[0] == "-n" && sedPrintRE.MatchString(args[1]) && !slices.ContainsFunc(args[2:], isFlag)
	case "find":
		return allowedFind(args)
	case "git":
		return allowedGit(args)
	case "go":
		return allowedGo(args)
	case "node":
		return allowedNodeTest(args)
	case "npx", "pnpx":
		return len(args) > 0 && allowedTool(strings.SplitN(args[0], "@", 2)[0], args[1:])
	case "npm", "pnpm", "yarn":
		return allowedPackageScript(args)
	case "pytest":
		return allowedPytest(args)
	case "python", "python3":
		return len(args) > 2 && args[0] == "-m" && args[1] == "pytest" && allowedPytest(args[2:])
	case "cargo":
		return allowedCargo(args)
	case "golangci-lint":
		return len(args) > 1 && args[0] == "run" && allowedFlags(args[1:], nil, nil) && scoped(args[1:], nil, isGoPackage)
	}
	return false
}

var sedPrintRE = regexp.MustCompile(`^[0-9]+(,([0-9]+|\$))?p$`)

func isFlag(a string) bool { return strings.HasPrefix(a, "-") }

// allowedFlags says whether every flag in args is one of allowed (exactly,
// or as --flag=value), skipping the value after each flag in valued. Words
// that aren't flags are left to the caller.
func allowedFlags(args, allowed, valued []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !isFlag(a) {
			continue
		}
		name, _, hasValue := strings.Cut(a, "=")
		switch {
		case slices.Contains(valued, name):
			if !hasValue {
				i++ // its value is the next word
			}
		case slices.Contains(allowed, name):
		default:
			return false
		}
	}
	return true
}

// scoped says whether args name at least one thing (a word that isn't a flag
// or a valued flag's value), and every such thing passes ok.
func scoped(args, valued []string, ok func(string) bool) bool {
	n := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if isFlag(a) {
			if name, _, has := strings.Cut(a, "="); slices.Contains(valued, name) && !has {
				i++
			}
			continue
		}
		if !ok(a) {
			return false
		}
		n++
	}
	return n > 0
}

// isGoPackage is a package pattern naming one package or a directory's
// own: never ./... or anything spread over the module.
func isGoPackage(p string) bool {
	return !strings.Contains(p, "...") && !strings.HasPrefix(p, "/") && p != "all" && p != "std" && p != "cmd"
}

// isTestFile is a test file by its name, inside the worktree: what a
// runner may be given, rather than any script (node desktop/scripts/x.mjs
// runs whatever it says, rewriting files included).
func isTestFile(p string) bool {
	if !isTestPath(p) {
		return false
	}
	base := path.Base(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch {
	case strings.Contains(base, ".test.") || strings.Contains(base, ".spec."):
		return true
	case ext == ".py":
		return strings.HasPrefix(base, "test_") || strings.HasSuffix(stem, "_test")
	}
	return strings.HasSuffix(stem, "_test")
}

// isTestPath is a file or directory to run tests in, inside the worktree.
func isTestPath(p string) bool {
	return p != "" && p != "." && p != "./" && !strings.HasPrefix(p, "/") && !strings.Contains(p, "..") && !strings.ContainsAny(p, "*?[")
}

func allowedFind(args []string) bool {
	predicates := []string{"-name", "-iname", "-path", "-ipath", "-wholename", "-regex", "-type", "-maxdepth", "-mindepth", "-newer", "-size", "-mtime", "-empty", "-print", "-print0", "-o", "-or", "-a", "-and", "-not", "-L", "-H", "-P"}
	for _, a := range args {
		if isFlag(a) && !slices.Contains(predicates, a) {
			return false // -exec, -delete, -fprint… and anything unknown
		}
	}
	return true
}

func allowedGit(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "diff", "log", "show", "status", "ls-files", "blame", "rev-parse", "merge-base", "grep":
	default:
		return false
	}
	for _, a := range args[1:] {
		name, _, _ := strings.Cut(a, "=")
		switch name {
		case "--output", "--ext-diff", "--textconv", "-O", "--open-files-in-pager", "--exec":
			return false
		}
		if strings.HasPrefix(a, "-O") {
			return false
		}
	}
	return true
}

// allowedGo is go test and go vet of named packages, with flags that only
// change what runs or how it reports.
func allowedGo(args []string) bool {
	if len(args) < 2 {
		return false
	}
	valued := []string{"-run", "-skip", "-count", "-timeout", "-tags", "-p", "-parallel", "-bench", "-benchtime", "-covermode", "-shuffle", "-vet"}
	allowed := []string{"-v", "-race", "-short", "-cover", "-failfast", "-benchmem", "-json"}
	switch args[0] {
	case "test", "vet":
		return allowedFlags(args[1:], allowed, valued) && scoped(args[1:], valued, isGoPackage)
	}
	return false
}

// allowedNodeTest is node --test of named files.
func allowedNodeTest(args []string) bool {
	if !slices.Contains(args, "--test") {
		return false
	}
	allowed := []string{"--test", "--experimental-strip-types", "--experimental-transform-types", "--no-warnings"}
	valued := []string{"--test-name-pattern", "--test-skip-pattern"}
	return allowedFlags(args, allowed, valued) && scoped(args, valued, isTestFile)
}

// allowedTool is a JavaScript tool run through npx or a package manager's
// exec: a test runner on named files, the type checker without output, or a
// linter that only reports.
func allowedTool(name string, args []string) bool {
	switch name {
	case "vitest":
		// vitest related <files> or vitest run <files>: an unfiltered run is
		// the whole suite.
		if len(args) == 0 || args[0] != "related" && args[0] != "run" {
			return false
		}
		// related takes the sources whose tests to run; run takes tests.
		named := isTestFile
		if args[0] == "related" {
			named = isTestPath
		}
		valued := []string{"-t", "--testNamePattern", "--project", "--reporter"}
		return allowedFlags(args[1:], []string{"--run", "--no-coverage", "--silent"}, valued) && scoped(args[1:], valued, named)
	case "jest":
		named := isTestFile
		if slices.Contains(args, "--findRelatedTests") {
			named = isTestPath
		}
		valued := []string{"-t", "--testNamePattern"}
		return allowedFlags(args, []string{"--findRelatedTests", "--runInBand", "--silent", "--ci"}, valued) && scoped(args, valued, named)
	case "tsc":
		valued := []string{"-p", "--project"}
		return slices.Contains(args, "--noEmit") && allowedFlags(args, []string{"--noEmit", "--pretty"}, valued) && !scoped(args, valued, func(string) bool { return true })
	case "oxlint", "eslint":
		valued := []string{"-c", "--config"}
		return allowedFlags(args, []string{"--quiet", "--max-warnings=0"}, valued)
	}
	return false
}

// allowedPackageScript is a package manager running a check script by name
// (typecheck or lint, which don't run tests or write files), or exec of a
// tool allowedTool takes. Any other script is the repository's to define and
// can do anything, the whole suite included.
func allowedPackageScript(args []string) bool {
	for len(args) >= 2 && (args[0] == "--prefix" || args[0] == "-C" || args[0] == "--dir") {
		if !isTestPath(args[1]) {
			return false
		}
		args = args[2:]
	}
	switch {
	case len(args) == 2 && args[0] == "run" && (args[1] == "typecheck" || args[1] == "lint"):
		return true
	case len(args) >= 2 && args[0] == "exec":
		rest := args[1:]
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		return len(rest) > 0 && allowedTool(rest[0], rest[1:])
	}
	return false
}

// allowedPytest is pytest of named files or directories.
func allowedPytest(args []string) bool {
	valued := []string{"-k", "-m", "-p", "--tb"}
	allowed := []string{"-x", "-q", "-v", "-vv", "-s", "--no-header"}
	for i, a := range args {
		if a == "-p" && (i+1 >= len(args) || args[i+1] != "no:cacheprovider") {
			return false // -p loads a plugin
		}
	}
	return allowedFlags(args, allowed, valued) && scoped(args, valued, func(p string) bool {
		file, _, _ := strings.Cut(p, "::")
		return isTestFile(file)
	})
}

// isCrate is one crate by name: -p takes glob patterns too, and '*' is the
// whole workspace.
var crateRE = regexp.MustCompile(`^[A-Za-z0-9_-]+(@[0-9A-Za-z.+-]+)?$`)

func isCrate(name string) bool { return crateRE.MatchString(name) }

// allowedCargo is cargo test, check or clippy of a named package.
func allowedCargo(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "test", "check", "clippy":
	default:
		return false
	}
	rest := args[1:]
	named := false
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; {
		case a == "-p" || a == "--package":
			if i+1 >= len(rest) || !isCrate(rest[i+1]) {
				return false
			}
			named = true
			i++
		case strings.HasPrefix(a, "--package="):
			if !isCrate(strings.TrimPrefix(a, "--package=")) {
				return false
			}
			named = true
		case a == "--":
			// The test binary's own: a name filter, and how it prints.
			for _, b := range rest[i+1:] {
				if isFlag(b) && b != "--nocapture" && b != "--exact" && b != "--quiet" {
					return false
				}
			}
			return named
		case a == "--lib" || a == "--tests" || a == "--quiet" || a == "-q":
		case a == "--test" || a == "--features":
			i++
		case isFlag(a):
			return false
		}
	}
	return named
}
