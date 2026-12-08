# append_file output

> Append text to the end of a file, creating it if missing. Use for logs and incremental output; for edits inside the file use edit_file.

## args

```json
{
  "content": "\nappended",
  "path": "/tmp/puru-tools-dump-4127163084/appendme.txt"
}
```

## output

```json
{
  "bytes": 9,
  "ok": true,
  "path": "/tmp/puru-tools-dump-4127163084/appendme.txt",
  "tool": "append_file"
}
```
