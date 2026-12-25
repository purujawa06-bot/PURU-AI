# run_shell_command output

> Run or manage shell commands on the host. Use action=run to execute (set background=true for long commands; when the background command finishes, PuruClaw is notified automatically with the sessionId, and logs can be read with action=read). action=list shows sessions, action=poll checks status, action=read reads output, action=kill stops a running session. Commands run with cwd inside the workspace unless overridden. For file work prefer the dedicated tools: read_file to read, write_file/edit_file to modify, grep to search contents, list_dir to browse. Note: restrict_workspace only limits the starting directory (cwd); the command itself can still access any path the host user can. Check get_env before assuming files outside the workspace are unreachable.

## args

```json
{
  "action": "run",
  "command": "echo hi",
  "timeout": 30
}
```

## output

```json
{
  "action": "run",
  "ok": true,
  "result": {
    "exit_code": 0,
    "ok": true,
    "output": "hi\n"
  },
  "tool": "run_shell_command"
}
```
