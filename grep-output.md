# grep output

> Search file contents using regular expression syntax, or literal text matching when literal is true. Use it to locate specific code, symbols, or text patterns, and narrow searches with path (a file or directory; defaults to the workspace) or include (a glob filter such as "*.go"). Returns matching file paths, line numbers, and line previews. Prefer this over run_shell_command grep/rg for workspace searches.

## args

```json
{
  "path": "/tmp/puru-tools-dump-2922458903",
  "pattern": "hello"
}
```

## output

```json
{
  "files_scanned": 5,
  "matches": [
    {
      "line": 1,
      "path": "/tmp/puru-tools-dump-2922458903/hello.txt",
      "text": "hello world"
    },
    {
      "line": 1,
      "path": "/tmp/puru-tools-dump-2922458903/sub/nested.txt",
      "text": "nested hello"
    }
  ],
  "ok": true,
  "path": "/tmp/puru-tools-dump-2922458903",
  "pattern": "hello",
  "tool": "grep",
  "total": 2,
  "truncated": false
}
```
