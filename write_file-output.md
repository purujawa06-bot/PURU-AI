# write_file output

> Write content to a file, replacing any existing content. Content is written byte-for-byte after argument decoding. Standard JSON escaping applies: \n for newline and \\n for a literal backslash-n sequence. If the file already exists you must set overwrite=true, which replaces the ENTIRE file. To add to or change part of an existing file without losing its current contents, use edit_file or append_file instead.

## args

```json
{
  "content": "hi\nthere\n",
  "overwrite": true,
  "path": "/tmp/puru-tools-dump-1115068963/written.txt"
}
```

## output

```
{
  "for_llm": "File written: /tmp/puru-tools-dump-1115068963/written.txt",
  "silent": true,
  "is_error": false,
  "async": false
}
```
