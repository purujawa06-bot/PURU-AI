# edit_file output

> Edit the contents of a file by finding and replacing exact text. When editing text from read_file output, preserve the exact indentation (tabs or spaces) and omit the line-number prefix, such as `1| `. Never include the prefix in old_string or new_string. By default old_string must identify a UNIQUE location: multiple matches fail, so add more surrounding context to disambiguate. If there is no exact match, the edit retries matching line-by-line while ignoring leading/trailing whitespace on each line. The edit fails if old_string is not found or is identical to new_string. Use write_file to create or overwrite a whole file.

## args

```json
{
  "new_string": "Puru",
  "old_string": "world",
  "path": "/tmp/puru-tools-dump-3692928219/editme.txt"
}
```

## output

```json
{
  "ok": true,
  "path": "/tmp/puru-tools-dump-3692928219/editme.txt",
  "tool": "edit_file"
}
```
