# list_dir output

> List the entries of a directory (top level only; files and subfolders, one per line with type and size). Use grep to search file contents and read_file to read matches. Prefer this over run_shell_command ls for browsing the workspace.

## args

```json
{
  "path": "/tmp/puru-tools-dump-2936632824"
}
```

## output

```json
{
  "entries": [
    {
      "name": "sub",
      "type": "dir"
    },
    {
      "name": "appendme.txt",
      "size": 6,
      "size_text": "6 B",
      "type": "file"
    },
    {
      "name": "editme.txt",
      "size": 14,
      "size_text": "14 B",
      "type": "file"
    },
    {
      "name": "hello.txt",
      "size": 32,
      "size_text": "32 B",
      "type": "file"
    },
    {
      "name": "written.txt",
      "size": 9,
      "size_text": "9 B",
      "type": "file"
    }
  ],
  "ok": true,
  "path": "/tmp/puru-tools-dump-2936632824",
  "tool": "list_dir",
  "total": 5,
  "truncated": false
}
```
