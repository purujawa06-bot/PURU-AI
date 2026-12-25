# write_file output

> Writes a file to the local filesystem, overwriting it only when overwrite is true (otherwise fails if the file exists). Missing parent directories are created automatically. Use this tool to create new files or overwrite existing files completely; for partial changes, use edit_file instead. Never use it on mcp.json (managed by mcp_manage).

## args

```json
{
  "content": "hi\nthere\n",
  "overwrite": true,
  "path": "/tmp/puru-tools-dump-2999475019/written.txt"
}
```

## output

```json
{
  "bytes": 9,
  "created": true,
  "ok": true,
  "path": "/tmp/puru-tools-dump-2999475019/written.txt",
  "tool": "write_file"
}
```
