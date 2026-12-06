# write_file output

> Write text to a file, creating parent directories as needed. Fails if the file exists unless overwrite is true. Use edit_file for targeted changes to existing files.

## args

```json
{
  "content": "hi\nthere\n",
  "overwrite": true,
  "path": "/tmp/puru-tools-dump-3608114843/written.txt"
}
```

## output

```json
{
  "bytes": 9,
  "created": true,
  "ok": true,
  "path": "/tmp/puru-tools-dump-3608114843/written.txt",
  "tool": "write_file"
}
```
