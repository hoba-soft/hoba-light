package agent

const commandHelp = `Usage: hobalight-agent [--config file] [--exclude pattern ...] [command]

No command shows help. A file or directory path alone runs backup.
Use ./<name> for paths whose names match a command.
Commands:
  mcp                                 Serve agent tools over MCP via stdin/stdout
  refresh                             Rebuild the local session cache from storage
  info                                Show agent settings
  view [--mode auto|text|hex] <file-hash> | <session> <file-path>
                                      Print file contents
  backup [path]                       Back up one file/directory or configured paths;
                                      --comment/-c text labels the session
  browse [--date YYYY-MM-DD]          Browse sessions by time or view the combined file tree
                                      Uses HOBALIGHT_PASSWORD and numbered slots; prompts as needed
  list [--date YYYY-MM-DD] [session] [relative/path]       List sessions or directory contents
  history <absolute-path> | history <session> <relative-file-path>
                                      Show versions of a file across sessions
                                      list/find/history accept --date YYYY-MM-DD (local time)
  find <name>                         Find files and session comments
  find <session> [relative/directory] <name>
  diff <old-session> <new-session>     Compare sessions; --mode auto|text|hex
  diff <old-session> <new-session> <path>
  diff <old-session> <old-path> <new-session> <new-path>
  diff <old-file-hash> <new-file-hash>  Compare file attributes and content
  restore <session-or-file-hash> [relative/path]
  restore-to <session> <relative/path-or-dot> <destination>
  restore-to <file-hash> <destination>

Options:`
