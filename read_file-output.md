# read_file output

> Read a text file from the local workspace and return its contents with line numbers, optionally sliced by start_line/length. Read a file before editing it and reuse the content already in context instead of re-reading. Default limit is 200 lines.

## args

```json
{
  "path": "/tmp/puru-tools-dump-1590285714/hello.txt"
}
```

## output

```json
{
  "content": "1|hello world\n2|line two\n3|line three",
  "end_line": 3,
  "next_start_line": null,
  "ok": true,
  "path": "/tmp/puru-tools-dump-1590285714/hello.txt",
  "start_line": 1,
  "tool": "read_file",
  "total_lines": 3,
  "truncated": false
}
```
