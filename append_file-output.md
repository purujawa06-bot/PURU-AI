# append_file output

> Append content to the end of a file. Standard JSON escaping applies: \n for newline and \\n for literal backslash-n.

## args

```json
{
  "content": "\nappended",
  "path": "/tmp/puru-tools-dump-1512200662/appendme.txt"
}
```

## output

```
{
  "for_llm": "Appended to /tmp/puru-tools-dump-1512200662/appendme.txt",
  "silent": true,
  "is_error": false,
  "async": false
}
```
