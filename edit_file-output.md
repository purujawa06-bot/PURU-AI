# edit_file output

> Edit a file by replacing old_text with new_text. The old_text must exist exactly in the file. Standard JSON escaping applies: \n for newline and \\n for literal backslash-n.

## args

```json
{
  "new_string": "Puru",
  "old_string": "world",
  "path": "/tmp/puru-tools-dump-1732109505/editme.txt"
}
```

## output

```
{
  "for_llm": "old_text is required",
  "silent": false,
  "is_error": true,
  "async": false
}
```
