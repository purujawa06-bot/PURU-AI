# edit_file_by_line output

> Replace the line range start_line..end_line with new content. Lines are 1-based. Prefer edit_file when you can match exact text.

## args

```json
{
  "content": "LINE-DUA",
  "path": "/tmp/puru-tools-dump-2007609258/hello.txt",
  "start_line": 2
}
```

## output

```json
{
  "end_line": 0,
  "ok": true,
  "path": "/tmp/puru-tools-dump-2007609258/hello.txt",
  "start_line": 2,
  "tool": "edit_file_by_line"
}
```
