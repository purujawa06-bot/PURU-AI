# append_file output

> Append content to the end of a file. Standard JSON escaping applies: \n for newline and \\n for literal backslash-n.

## args

```json
{
  "content": "\nappended",
  "path": "C:\\Users\\LENOVO\\AppData\\Local\\Temp\\puru-tools-dump-4002214219\\appendme.txt"
}
```

## output

```
{
  "for_llm": "Appended to C:\\Users\\LENOVO\\AppData\\Local\\Temp\\puru-tools-dump-4002214219\\appendme.txt",
  "silent": true,
  "is_error": false,
  "async": false
}
```
