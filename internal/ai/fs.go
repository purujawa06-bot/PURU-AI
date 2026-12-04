// Package ai: lightweight local assistant agent.
//
// Tools (all jailed to Workspace when
// Config.RestrictWorkspace is true) — declarations mirror picoclaw:
//   - read_file (path, start_line, length), write_file (path, content, overwrite),
//     list_dir (path), edit_file (path, old_string, new_string),
//     edit_file_by_line (path, start_line, end_line, content),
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
	"fmt"
	"os"
	"path/filepath"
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

func editLocalFileByLine(workspace string, restrict bool, p string, startLine, endLine int64, content string) error {
	abs, err := resolvePath(workspace, restrict, p)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return outputErr("edit_file.read_failed", p, err)
	}
	s := string(b)
	hasNL := strings.HasSuffix(s, "\n")
	var lines []string
	if s == "" {
		lines = []string{}
	} else {
		lines = strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	if startLine <= 0 {
		return outputErr("edit_file_by_line.start_min")
	}
	if endLine == 0 {
		endLine = startLine
	}
	if endLine < startLine {
		return outputErr("edit_file_by_line.end_first", endLine, startLine)
	}
	if startLine > int64(len(lines)) || endLine > int64(len(lines)) {
		return outputErr("edit_file_by_line.out_of_bounds", startLine, endLine, len(lines))
	}
	var rep []string
	if content != "" {
		rep = strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	}
	s1, e1 := int(startLine-1), int(endLine)
	newLines := append(append(append([]string{}, lines[:s1]...), rep...), lines[e1:]...)
	out := strings.Join(newLines, "\n")
	if hasNL && len(newLines) > 0 {
		out += "\n"
	}
	return os.WriteFile(abs, []byte(out), 0o644)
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
