# read_file output

> Read the contents of a text file. Each line is prefixed by its 1-based line number as <line>|<content>; the prefix is for reference and is not part of the file content. Use start_line and length to read large files in sections: prefer one larger read over many small slices, and use grep to find specific content in large files. Read a file before editing it and reuse content already in context instead of re-reading. Default limit is 200 lines, capped at 2000. Directory paths belong to list_dir.

## args

```json
{
  "path": "/tmp/puru-tools-dump-3714040845/hello.txt"
}
```

## output

```json
{
  "content": "1|hello world\n2|line two\n3|line three",
  "end_line": 3,
  "next_start_line": null,
  "ok": true,
  "path": "/tmp/puru-tools-dump-3714040845/hello.txt",
  "start_line": 1,
  "tool": "read_file",
  "total_lines": 3,
  "truncated": false
}
```
