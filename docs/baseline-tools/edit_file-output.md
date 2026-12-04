# edit_file output

> Edit a file by replacing old_text with new_text. The old_text must exist exactly in the file. Standard JSON escaping applies: \n for newline and \\n for literal backslash-n.

## args

```json
{
  "new_string": "Puru",
  "old_string": "world",
  "path": "C:\\Users\\LENOVO\\AppData\\Local\\Temp\\puru-tools-dump-4002214219\\editme.txt"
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
