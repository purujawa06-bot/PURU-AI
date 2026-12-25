// Package ai: lightweight local assistant agent.
//
// Tools (all jailed to Workspace when
// Config.RestrictWorkspace is true) — declarations mirror picoclaw:
//   - read_file (path, start_line, length), write_file (path, content, overwrite),
//     list_dir (path), edit_file (path, old_string, new_string),
//     append_file (path, content), grep (pattern, path, include, literal,
//     case_sensitive, limit),
//     run_shell_command (action
//     wajib: run/list/poll/read/kill; command, sessionId, background, cwd,
//     timeout opsional)
//   - telegram_sendfile, telegram_getuser (need a Telegram request context)
//   - get_env (environment info)
//
// No VFS, no sandbox, no web, no fallback, no skills.
package ai

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const maxExecOutput = 20_000

// defaultReadFileLines and maxReadFileLines cap one read_file call
// (line-based pagination, anti context-overflow).
const (
	defaultReadFileLines = 200
	maxReadFileLines     = 2000
)

// resolvePath maps an absolute tool path to a cleaned absolute filesystem
// path. When restrict is true the result is jailed inside workspace.
// Relative paths are rejected: every tool receives absolute paths only.
func resolvePath(workspace string, restrict bool, p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", outputErr("fs.path_empty")
	}
	if !filepath.IsAbs(p) {
		return "", outputErr("fs.path_not_absolute", p)
	}
	if restrict {
		abs := filepath.Clean(p)
		if !insideDir(abs, workspace) {
			return "", outputErr("fs.outside_workspace", p)
		}
		return abs, nil
	}
	return filepath.Clean(p), nil
}

func insideDir(abs, dir string) bool {
	rel, err := filepath.Rel(dir, abs)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..")
}

// resolveWorkdir jails exec workdir the same way. Empty = workspace.
// Result is guaranteed to exist and be a directory so cmd.Start doesn't fail
// with a generic chdir message — the AI gets a clear message for self-correction.
func resolveWorkdir(workspace string, restrict bool, w string) (string, error) {
	if strings.TrimSpace(w) == "" {
		if strings.TrimSpace(workspace) == "" {
			return workspace, nil
		}
		if st, err := os.Stat(workspace); err != nil {
			if os.IsNotExist(err) {
				return "", outputErr("fs.workspace_not_found", workspace)
			}
			return "", outputErr("fs.workspace_not_accessible", workspace, err)
		} else if !st.IsDir() {
			return "", outputErr("fs.workspace_not_dir", workspace)
		}
		return workspace, nil
	}
	abs, err := resolvePath(workspace, restrict, w)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", outputErr("fs.cwd_not_found", w)
		}
		return "", outputErr("fs.cwd_not_accessible", w, err)
	}
	if !st.IsDir() {
		return "", outputErr("fs.cwd_not_dir", w)
	}
	return abs, nil
}

func editLocalFile(workspace string, restrict bool, p, oldStr, newStr string) error {
	abs, err := resolvePath(workspace, restrict, p)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return outputErr("edit_file.read_failed", p, err)
	}
	s := string(b)

	// 1. Exact match (fast path)
	if n := strings.Count(s, oldStr); n == 1 {
		return os.WriteFile(abs, []byte(strings.Replace(s, oldStr, newStr, 1)), 0o644)
	} else if n > 1 {
		return outputErr("edit_file.old_ambiguous", n)
	}

	// 2. Line-based fuzzy match (ignores leading/trailing whitespace and line endings)
	contentLines := strings.Split(s, "\n")
	searchLines := strings.Split(strings.TrimSpace(oldStr), "\n")

	if len(searchLines) == 0 || (len(searchLines) == 1 && searchLines[0] == "") {
		return outputErr("edit_file.old_empty")
	}

	var matchIdx = -1
	var matchesFound = 0

	for i := 0; i <= len(contentLines)-len(searchLines); i++ {
		match := true
		for j := 0; j < len(searchLines); j++ {
			cLine := strings.TrimSpace(contentLines[i+j])
			sLine := strings.TrimSpace(searchLines[j])
			if cLine != sLine {
				match = false
				break
			}
		}
		if match {
			matchesFound++
			matchIdx = i
		}
	}

	if matchesFound == 1 {
		preLines := contentLines[:matchIdx]
		postLines := contentLines[matchIdx+len(searchLines):]

		var result strings.Builder
		for _, l := range preLines {
			result.WriteString(l)
			result.WriteByte('\n')
		}
		result.WriteString(newStr)
		if len(postLines) > 0 {
			if !strings.HasSuffix(newStr, "\n") {
				result.WriteByte('\n')
			}
			for i, l := range postLines {
				result.WriteString(l)
				if i < len(postLines)-1 {
					result.WriteByte('\n')
				}
			}
		}
		return os.WriteFile(abs, []byte(result.String()), 0o644)
	}

	if matchesFound > 1 {
		return outputErr("edit_file.fuzzy_ambiguous", matchesFound)
	}

	return outputErr("edit_file.old_missing", p)
}

const (
	grepDefaultLimit     = 100
	grepMaxLimit         = 1000
	grepMaxFileBytes     = 1_000_000
	grepLinePreviewRunes = 500
)

var errGrepLimitReached = errors.New("grep limit reached")

// grepLocal searches files under p (a file, or a directory recursively;
// empty path = workspace root) for pattern, OpenCode grep parity: regex by
// default, literal text when literal is true, optional glob include filter,
// returns matching paths, line numbers, and line previews.
func grepLocal(ctx context.Context, workspace string, restrict bool, p, pattern, include string, literal, caseSensitive bool, limit int) (map[string]any, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return nil, outputErr("grep.pattern_required")
	}
	if limit <= 0 {
		limit = grepDefaultLimit
	}
	if limit > grepMaxLimit {
		limit = grepMaxLimit
	}
	expr := pattern
	if literal {
		expr = regexp.QuoteMeta(pattern)
	}
	if !caseSensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, outputErr("grep.invalid_regex", err)
	}

	root := filepath.Clean(workspace)
	displayPath := workspace
	if strings.TrimSpace(p) != "" {
		abs, err := resolvePath(workspace, restrict, p)
		if err != nil {
			return nil, err
		}
		root = abs
		displayPath = p
	}
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, outputErr("grep.path_not_found", displayPath)
		}
		return nil, outputErr("grep.stat_failed", err)
	}

	matches := []map[string]any{}
	filesScanned := 0
	truncated := false

	scanFile := func(abs string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() || st.Size() > grepMaxFileBytes {
			return nil
		}
		if include != "" && !grepIncludeMatch(abs, root, include) {
			return nil
		}
		f, err := os.Open(abs)
		if err != nil {
			return nil
		}
		defer f.Close()
		filesScanned++
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := sc.Text()
			if strings.ContainsRune(line, 0) {
				continue
			}
			loc := re.FindStringIndex(line)
			if loc == nil {
				continue
			}
			if len(matches) >= limit {
				truncated = true
				return errGrepLimitReached
			}
			matches = append(matches, map[string]any{
				"path": abs,
				"line": lineNo,
				"text": grepLinePreview(line, loc),
			})
		}
		return nil
	}

	var walkErr error
	if !info.IsDir() {
		walkErr = scanFile(root)
	} else {
		var walk func(dir string) error
		walk = func(dir string) error {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil
			}
			for _, e := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				full := filepath.Join(dir, e.Name())
				if e.IsDir() {
					if skipGrepDir(e.Name()) {
						continue
					}
					if err := walk(full); err != nil {
						return err
					}
					continue
				}
				if err := scanFile(full); err != nil {
					return err
				}
			}
			return nil
		}
		walkErr = walk(root)
	}
	if walkErr != nil && !errors.Is(walkErr, errGrepLimitReached) {
		return nil, walkErr
	}

	return map[string]any{
		"path":          displayPath,
		"pattern":       pattern,
		"matches":       matches,
		"total":         len(matches),
		"truncated":     truncated,
		"files_scanned": filesScanned,
	}, nil
}

func skipGrepDir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "vendor", "dist", "build", "target", "__pycache__":
		return true
	}
	return false
}

// grepIncludeMatch reports whether abs passes the include glob filter.
// Supports one level of {a,b} alternation and a leading "**/" prefix.
func grepIncludeMatch(abs, root, include string) bool {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		rel = abs
	}
	rel = filepath.ToSlash(rel)
	base := filepath.Base(abs)
	for _, pat := range expandBraces(strings.TrimSpace(include)) {
		pat = filepath.ToSlash(strings.TrimSpace(pat))
		if pat == "" {
			continue
		}
		if !strings.Contains(pat, "/") {
			if ok, _ := path.Match(pat, base); ok {
				return true
			}
			continue
		}
		if ok, _ := path.Match(pat, rel); ok {
			return true
		}
		if strings.HasPrefix(pat, "**/") {
			rest := pat[3:]
			if ok, _ := path.Match(rest, base); ok {
				return true
			}
			if ok, _ := path.Match(rest, rel); ok {
				return true
			}
		}
	}
	return false
}

func expandBraces(s string) []string {
	i := strings.Index(s, "{")
	if i < 0 {
		return []string{s}
	}
	j := strings.Index(s[i:], "}")
	if j < 0 {
		return []string{s}
	}
	j += i
	alts := strings.Split(s[i+1:j], ",")
	var out []string
	for _, alt := range alts {
		out = append(out, expandBraces(s[:i]+alt+s[j+1:])...)
	}
	return out
}

// grepLinePreview windows long lines around their first match.
func grepLinePreview(line string, loc []int) string {
	r := []rune(line)
	if len(r) <= grepLinePreviewRunes {
		return line
	}
	matchStart := len([]rune(line[:loc[0]]))
	start := matchStart - 200
	if start < 0 {
		start = 0
	}
	end := start + grepLinePreviewRunes
	if end > len(r) {
		end = len(r)
		start = end - grepLinePreviewRunes
		if start < 0 {
			start = 0
		}
	}
	out := string(r[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(r) {
		out += "…"
	}
	return out
}

// readLocalFile reads path with line pagination and returns structured content.
func readLocalFile(workspace string, restrict bool, p string, startLine, length int64) (map[string]any, error) {
	abs, err := resolvePath(workspace, restrict, p)
	if err != nil {
		return nil, err
	}
	if startLine <= 0 {
		startLine = 1
	}
	if length <= 0 {
		return nil, outputErr("read_file.length_min")
	}
	if length > maxReadFileLines {
		length = maxReadFileLines
	}
	f, err := os.Open(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, outputErr("read_file.not_found", p)
		}
		if os.IsPermission(err) {
			return nil, outputErr("read_file.access_denied", p)
		}
		return nil, outputErr("read_file.open_failed", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, outputErr("read_file.stat_failed", err)
	}
	if st.IsDir() {
		return nil, outputErr("read_file.is_dir", p)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 256*1024)
	var all []string
	for sc.Scan() {
		line := sc.Text()
		if strings.ContainsRune(line, 0) {
			return nil, outputErr("read_file.binary")
		}
		all = append(all, line)
	}
	if err := sc.Err(); err != nil {
		return nil, outputErr("read_file.read_failed", err)
	}
	total := len(all)
	if total == 0 || startLine > int64(total) {
		return map[string]any{
			"path": p, "start_line": startLine, "end_line": int64(0), "total_lines": total,
			"truncated": false, "next_start_line": nil, "content": "",
		}, nil
	}
	startIdx := int(startLine - 1)
	endIdx := startIdx + int(length)
	if endIdx > total {
		endIdx = total
	}
	page := all[startIdx:endIdx]
	numbered := make([]string, len(page))
	for i, line := range page {
		numbered[i] = fmt.Sprintf("%d|%s", startIdx+i+1, line)
	}
	truncated := endIdx < total
	var next any
	if truncated {
		next = endIdx + 1
	}
	return map[string]any{
		"path":            p,
		"start_line":      startIdx + 1,
		"end_line":        endIdx,
		"total_lines":     total,
		"truncated":       truncated,
		"next_start_line": next,
		"content":         strings.Join(numbered, "\n"),
	}, nil
}

// writeLocalFile writes content, replacing any existing file. Without
// overwrite=true an existing file is refused with a hint to use
// append_file/edit_file instead. It returns whether the file was newly created.
func writeLocalFile(workspace string, restrict bool, p, content string, overwrite bool) (bool, error) {
	abs, err := resolvePath(workspace, restrict, p)
	if err != nil {
		return false, err
	}
	created := true
	if info, err := os.Stat(abs); err == nil {
		if info.IsDir() {
			return false, outputErr("write_file.is_dir", p)
		}
		if !overwrite {
			return false, outputErr("write_file.exists", p)
		}
		created = false
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		return false, err
	}
	return created, nil
}

// appendLocalFile appends content to the end of a file, creating it when
// absent (picoclaw append_file parity).
func appendLocalFile(workspace string, restrict bool, p, content string) error {
	abs, err := resolvePath(workspace, restrict, p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(content)
	return err
}

// listLocalDir lists files/dirs. Empty path = workspace root.
func listLocalDir(workspace string, restrict bool, p string) (map[string]any, error) {
	if strings.TrimSpace(p) == "" {
		p = "."
	}
	abs, err := resolvePath(workspace, restrict, p)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, outputErr("list_dir.read_failed", err)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() && !entries[j].IsDir() {
			return true
		}
		if !entries[i].IsDir() && entries[j].IsDir() {
			return false
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	maxEntries := 1000
	truncated := len(entries) > maxEntries
	outEntries := make([]map[string]any, 0, min(len(entries), maxEntries))
	for i, e := range entries {
		if i >= maxEntries {
			break
		}
		entry := map[string]any{"name": e.Name()}
		if e.IsDir() {
			entry["type"] = "dir"
		} else {
			entry["type"] = "file"
			info, err := e.Info()
			if err == nil {
				entry["size"] = info.Size()
				entry["size_text"] = formatSize(info.Size())
			} else {
				entry["size"] = nil
				entry["size_text"] = outputText("list_dir.unknown_size")
			}
		}
		outEntries = append(outEntries, entry)
	}
	return map[string]any{
		"path":      p,
		"entries":   outEntries,
		"total":     len(entries),
		"truncated": truncated,
	}, nil
}

func defaultShell() (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C"}
	}
	return "sh", []string{"-c"}
}

func formatSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
