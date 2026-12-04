# exec output

> Execute shell commands. Use background=true for long-running commands (returns sessionId). Use pty=true for interactive commands (can combine with background=true). Use poll/read/write/send-keys/kill with sessionId to manage background sessions. Sessions auto-cleanup 30 minutes after process exits; use kill to terminate early. Output buffer limit: 1MB.

## args

```json
{
  "action": "run",
  "command": "echo hi",
  "timeout": 30
}
```

## output

```
{
  "for_llm": "{\"success\":true,\"exit_code\":0,\"output\":\"hi\\n\"}",
  "silent": false,
  "is_error": false,
  "async": false
}
```
